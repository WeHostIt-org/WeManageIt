package workload

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestExpandSecrets(t *testing.T) {
	const odd = "a: b\n  privileged: true\n$HOME ${secret:OTHER} \"'#"
	values := func(name string) (string, error) {
		switch name {
		case "DB":
			return odd, nil
		case "NUMBER":
			return "0123", nil
		}
		return "", errors.New("There is no secret " + name)
	}
	file := "services:\n  web:\n    image: nginx:1.27\n    mem_limit: 64m\n    cpus: 0.5\n    pids_limit: 50\n    environment:\n      A: ${secret:DB}\n      N: ${secret:NUMBER}\n      URL: postgres://app:${secret:NUMBER}@db/shop\n" +
		"  list:\n    image: nginx:1.27\n    mem_limit: 64m\n    cpus: 0.5\n    pids_limit: 50\n    environment: [\"B=${secret:DB}\", PLAIN=1]\n"
	out, names, err := ExpandSecrets(file, values)
	if err != nil || !reflect.DeepEqual(names, []string{"DB", "NUMBER"}) {
		t.Fatalf("%v %v", names, err)
	}
	// The policy takes the result, and each value is only text: it adds no
	// key and is not read as a reference or a variable again.
	prepared, err := PrepareCompose(7, out)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Services map[string]struct {
			Environment any
			Privileged  bool
		}
	}
	if err := yaml.Unmarshal([]byte(prepared), &got); err != nil {
		t.Fatal(err)
	}
	escaped := strings.ReplaceAll(odd, "$", "$$")
	env := got.Services["web"].Environment.(map[string]any)
	if env["A"] != escaped || env["N"] != "0123" || env["URL"] != "postgres://app:0123@db/shop" || got.Services["web"].Privileged {
		t.Fatalf("%#v", env)
	}
	if list := got.Services["list"].Environment.([]any); list[0] != "B="+escaped || list[1] != "PLAIN=1" {
		t.Fatalf("%#v", list)
	}
	if !reflect.DeepEqual(SecretRefs(file), names) || len(ComposeServices(WithoutSecrets(file))) != 2 {
		t.Fatal("the file cannot be read without its secrets")
	}
	// Unknown names say so. Everywhere but in an environment's values the
	// reference is refused.
	if _, _, err := ExpandSecrets(strings.ReplaceAll(file, "NUMBER", "MISSING"), values); err == nil || !strings.Contains(err.Error(), "MISSING") {
		t.Fatalf("an unknown secret: %v", err)
	}
	for _, bad := range []string{
		strings.Replace(file, "nginx:1.27", "${secret:DB}", 1),
		strings.Replace(file, "      N: ", "      ${secret:DB}: ", 1),
		strings.Replace(file, "PLAIN=1", "\"${secret:DB}=1\"", 1),
		strings.Replace(file, "PLAIN=1", "\"${secret:DB}\"", 1),
		strings.Replace(file, "${secret:NUMBER}", "${secret:NUMBER", 1),
		strings.Replace(file, "${secret:NUMBER}", "${HOME}${secret:NUMBER}", 1),
	} {
		out, _, err := ExpandSecrets(bad, values)
		if err == nil {
			_, err = PrepareCompose(7, out)
		}
		if err == nil {
			t.Errorf("taken:\n%s", bad)
		} else if strings.Contains(err.Error(), "privileged") {
			t.Errorf("an error quotes a value: %v", err)
		}
	}
	if out, names, err := ExpandSecrets("services: {}", values); out != "services: {}" || names != nil || err != nil {
		t.Fatal("a file without references was changed")
	}
}
