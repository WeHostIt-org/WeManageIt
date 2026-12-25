package containers

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestBindingMetadataAndRemoval(t *testing.T) {
	old := exampleInspection(t)
	old.Config["Labels"] = map[string]any{bindingsLabel: `{"TOKEN":"SHARED_TOKEN"}`, "team": "ops"}
	old.bound = map[string]string{"TOKEN": "SHARED_TOKEN"}
	old.Config["Env"] = []string{"TOKEN=hidden\nmultiline-value", "PUBLIC=retained"}
	in, err := inputFromInspection(old)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(in)
	if strings.Contains(string(raw), "hidden") || strings.Contains(string(raw), bindingsLabel) || in.Bindings["TOKEN"] != "SHARED_TOKEN" || !reflect.DeepEqual(in.Env, []string{"PUBLIC=retained"}) {
		t.Fatal("editor leaked or lost binding", string(raw))
	}
	in.Bindings = nil
	cfg, err := replacementConfig(old, in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg["Env"], []string{"PUBLIC=retained"}) {
		t.Fatal("removed secret retained", cfg["Env"])
	}
	if cfg["Labels"].(map[string]string)[bindingsLabel] != "" {
		t.Fatal("binding metadata retained")
	}
	in.Bindings = map[string]string{"TOKEN": "SHARED_TOKEN"}
	in.Env = append(in.Env, "TOKEN=rotated")
	cfg, err = replacementConfig(old, in)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(cfg["Labels"])
	if strings.Contains(string(raw), "rotated") || !strings.Contains(string(raw), "SHARED_TOKEN") {
		t.Fatal("labels must contain only references")
	}
	if !reflect.DeepEqual(cfg["Env"], in.Env) {
		t.Fatal("rotated binding lost")
	}
}
func TestInvalidBindingMetadata(t *testing.T) {
	for _, raw := range []string{"not-json", `{"BAD-KEY":"NAME"}`, `{"TOKEN":1}`} {
		old := exampleInspection(t)
		old.Config["Labels"] = map[string]any{bindingsLabel: raw}
		if in, err := inputFromInspection(old); err != nil || len(in.Bindings) != 0 || old.unconfirmed() != nil {
			t.Fatal("invalid metadata accepted", raw, err)
		}
	}
	in := CreateInput{Name: "app", Image: "nginx", Restart: "no", Labels: map[string]string{bindingsLabel: `{"TOKEN":"INJECTED"}`}}
	cfg, err := BuildConfig(in)
	if err != nil {
		t.Fatal(err)
	}
	if cfg["Labels"].(map[string]string)[bindingsLabel] != "" {
		t.Fatal("unvalidated metadata injection")
	}
}
