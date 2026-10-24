package ingest

import (
	"crypto/md5"
	"encoding/binary"
	"encoding/json"
	"strconv"
	"testing"

	"wemanageit/internal/telemetry/model"
)

func lbls(kv ...string) model.Labels {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return model.FromMap(m)
}

func TestRelabel(t *testing.T) {
	r := DefaultReplacement
	cases := []struct {
		name string
		in   model.Labels
		cfgs []RelabelConfig
		want model.Labels // nil: dropped
	}{
		{
			name: "replace host from address",
			in:   lbls("__address__", "10.0.0.1:9100"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"__address__"}, Regex: "(.*):\\d+", TargetLabel: "host", Replacement: r}},
			want: lbls("__address__", "10.0.0.1:9100", "host", "10.0.0.1"),
		},
		{
			name: "replace with no match leaves the set",
			in:   lbls("a", "x"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"a"}, Regex: "y", TargetLabel: "b", Replacement: r}},
			want: lbls("a", "x"),
		},
		{
			name: "regex is anchored",
			in:   lbls("a", "xyz"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"a"}, Regex: "y", Action: RelabelDrop}},
			want: lbls("a", "xyz"),
		},
		{
			name: "join with separator and literal replacement",
			in:   lbls("a", "1", "b", "2"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"a", "b"}, Separator: "-", Regex: "1-2", TargetLabel: "c", Replacement: "matched"}},
			want: lbls("a", "1", "b", "2", "c", "matched"),
		},
		{
			name: "default separator",
			in:   lbls("a", "1", "b", "2"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"a", "b"}, TargetLabel: "c", Replacement: r}},
			want: lbls("a", "1", "b", "2", "c", "1;2"),
		},
		{
			name: "empty replacement removes the target",
			in:   lbls("a", "1", "b", "2"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"a"}, TargetLabel: "b", Replacement: ""}},
			want: lbls("a", "1"),
		},
		{
			name: "templated target label",
			in:   lbls("__meta_x", "team"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"__meta_x"}, Regex: "(.+)", TargetLabel: "${1}_label", Replacement: "yes"}},
			want: lbls("__meta_x", "team", "team_label", "yes"),
		},
		{
			name: "keep matching",
			in:   lbls("job", "node"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"job"}, Regex: "node|api", Action: RelabelKeep}},
			want: lbls("job", "node"),
		},
		{
			name: "keep drops non-matching",
			in:   lbls("job", "db"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"job"}, Regex: "node|api", Action: RelabelKeep}},
		},
		{
			name: "drop by metric name",
			in:   lbls("__name__", "go_gc_duration_seconds"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"__name__"}, Regex: "go_.*", Action: RelabelDrop}},
		},
		{
			name: "labelmap kubernetes pod labels",
			in:   lbls("__meta_kubernetes_pod_label_app", "web", "__meta_kubernetes_pod_label_tier", "front", "x", "1"),
			cfgs: []RelabelConfig{{Regex: "__meta_kubernetes_pod_label_(.+)", Action: RelabelLabelMap, Replacement: r}},
			want: lbls("__meta_kubernetes_pod_label_app", "web", "__meta_kubernetes_pod_label_tier", "front", "x", "1", "app", "web", "tier", "front"),
		},
		{
			name: "labeldrop",
			in:   lbls("__name__", "m", "tmp_a", "1", "tmp_b", "2", "keep", "3"),
			cfgs: []RelabelConfig{{Regex: "tmp_.*", Action: RelabelLabelDrop}},
			want: lbls("__name__", "m", "keep", "3"),
		},
		{
			name: "labelkeep",
			in:   lbls("__name__", "m", "a", "1", "b", "2"),
			cfgs: []RelabelConfig{{Regex: "__name__|a", Action: RelabelLabelKeep}},
			want: lbls("__name__", "m", "a", "1"),
		},
		{
			name: "lowercase and uppercase",
			in:   lbls("a", "MiXeD"),
			cfgs: []RelabelConfig{
				{SourceLabels: []string{"a"}, TargetLabel: "lo", Action: RelabelLowercase},
				{SourceLabels: []string{"a"}, TargetLabel: "up", Action: RelabelUppercase},
			},
			want: lbls("a", "MiXeD", "lo", "mixed", "up", "MIXED"),
		},
		{
			name: "keepequal keeps",
			in:   lbls("a", "1", "b", "1"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"a"}, TargetLabel: "b", Action: RelabelKeepEqual}},
			want: lbls("a", "1", "b", "1"),
		},
		{
			name: "keepequal drops",
			in:   lbls("a", "1", "b", "2"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"a"}, TargetLabel: "b", Action: RelabelKeepEqual}},
		},
		{
			name: "dropequal drops",
			in:   lbls("a", "1", "b", "1"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"a"}, TargetLabel: "b", Action: RelabelDropEqual}},
		},
		{
			name: "reserved target is skipped",
			in:   lbls("a", "1"),
			cfgs: []RelabelConfig{{SourceLabels: []string{"a"}, TargetLabel: model.Environment, Replacement: "x"}},
			want: lbls("a", "1"),
		},
		{
			name: "labelmap cannot create reserved labels",
			in:   lbls("x_wmi_tenant", "t"),
			cfgs: []RelabelConfig{{Regex: "x_(.+)", Action: RelabelLabelMap, Replacement: r}},
			want: lbls("x_wmi_tenant", "t"),
		},
		{
			name: "rules apply in order",
			in:   lbls("__name__", "m", "env", "staging"),
			cfgs: []RelabelConfig{
				{SourceLabels: []string{"env"}, Regex: "staging", TargetLabel: "env", Replacement: "stage"},
				{SourceLabels: []string{"env"}, Regex: "stage", Action: RelabelKeep},
			},
			want: lbls("__name__", "m", "env", "stage"),
		},
	}
	for _, c := range cases {
		got, keep := Relabel(c.in, c.cfgs)
		if c.want == nil {
			if keep {
				t.Errorf("%s: kept %s", c.name, got)
			}
			continue
		}
		if !keep || !got.Equal(c.want) {
			t.Errorf("%s: got %s (keep %v), want %s", c.name, got, keep, c.want)
		}
	}
}

func TestRelabelHashMod(t *testing.T) {
	cfg := []RelabelConfig{{SourceLabels: []string{"__address__"}, Modulus: 8, TargetLabel: "__tmp_hash", Action: RelabelHashMod}}
	got, _ := Relabel(lbls("__address__", "node-1:9100"), cfg)
	sum := md5.Sum([]byte("node-1:9100"))
	want := strconv.FormatUint(binary.BigEndian.Uint64(sum[8:])%8, 10)
	if got.Get("__tmp_hash") != want {
		t.Fatalf("hash %q, want %q", got.Get("__tmp_hash"), want)
	}
	// Sharding: keep shard 0 only.
	cfg = append(cfg, RelabelConfig{SourceLabels: []string{"__tmp_hash"}, Regex: "0", Action: RelabelKeep})
	kept := 0
	for i := 0; i < 400; i++ {
		if _, keep := Relabel(lbls("__address__", "host-"+strconv.Itoa(i)), cfg); keep {
			kept++
		}
	}
	if kept < 20 || kept > 80 {
		t.Fatalf("kept %d of 400 for 1/8 shard", kept)
	}
}

func TestValidateRelabel(t *testing.T) {
	bad := []RelabelConfig{
		{Action: "explode"},
		{Regex: "(", Action: RelabelKeep},
		{SourceLabels: []string{"a"}, Action: RelabelReplace},
		{SourceLabels: []string{"a"}, TargetLabel: model.Environment, Replacement: "x"},
		{SourceLabels: []string{"a"}, TargetLabel: model.Tenant, Action: RelabelLowercase},
		{SourceLabels: []string{"a"}, TargetLabel: "h", Action: RelabelHashMod},
		{SourceLabels: []string{"a"}, TargetLabel: "1bad", Action: RelabelUppercase},
		{SourceLabels: []string{"a"}, Regex: "x", Action: RelabelLabelDrop},
		{Regex: "(.*)", Replacement: model.Source, Action: RelabelLabelMap},
	}
	for i, c := range bad {
		if err := ValidateRelabel([]RelabelConfig{c}); err == nil {
			t.Errorf("case %d accepted: %+v", i, c)
		}
	}
	good := []RelabelConfig{
		{SourceLabels: []string{"a"}, TargetLabel: "b", Replacement: "$1"},
		{SourceLabels: []string{"a"}, Regex: "(.+)", TargetLabel: "${1}", Replacement: "x"},
		{Regex: "tmp_.*", Action: "LabelDrop"},
		{SourceLabels: []string{"a"}, TargetLabel: "h", Modulus: 4, Action: RelabelHashMod},
	}
	if err := ValidateRelabel(good); err != nil {
		t.Fatal(err)
	}
}

func TestRelabelConfigJSONDefaults(t *testing.T) {
	var cfgs []RelabelConfig
	if err := json.Unmarshal([]byte(`[{"source_labels":["a","b"],"target_label":"c"},{"action":"drop","regex":"x","source_labels":["a"]},{"source_labels":["a"],"target_label":"d","replacement":""}]`), &cfgs); err != nil {
		t.Fatal(err)
	}
	if c := cfgs[0]; c.Separator != ";" || c.Regex != "(.*)" || c.Replacement != "$1" || c.Action != RelabelReplace {
		t.Fatalf("%+v", c)
	}
	got, keep := Relabel(lbls("a", "1", "b", "2", "d", "old"), cfgs)
	if !keep || !got.Equal(lbls("a", "1", "b", "2", "c", "1;2")) {
		t.Fatalf("%s %v", got, keep)
	}
}
