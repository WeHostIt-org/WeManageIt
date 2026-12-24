package deploypolicy

import (
	"strings"
	"testing"
)

func TestFromManifests(t *testing.T) {
	root := `{containers: [{name: app, image: "example/app:1", securityContext: {privileged: true}}]}`
	list, err := FromManifests([]string{
		"apiVersion: v1\nkind: ConfigMap\nmetadata: {name: site}\ndata: {1: a}\n---\n---\napiVersion: v1\nkind: Pod\nmetadata: {name: one}\nspec: " + root + "\n",
		`{"apiVersion":"v1","kind":"List","items":[{"apiVersion":"v1","kind":"Pod","metadata":{"generateName":"two-","namespace":"lab"},"spec":{"containers":[{"name":"a","image":"a"}]}}]}`,
	}, "shop")
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	if list[0].Subject() != "workload shop/one" || list[1].Subject() != "workload lab/two-" || list[0].Kind != "Pod" {
		t.Fatalf("%s, %s", list[0].Subject(), list[1].Subject())
	}
	v := Check([]Rule{ruleOf("privileged")}, list[0].Items, nil)
	if len(v) != 1 || v[0].String() != "Pod shop/one (app): runs privileged" || !strings.Contains(v[0].Fix, "securityContext") {
		t.Fatalf("%+v", v)
	}
	// Without a namespace anywhere it is the cluster's default.
	if list, err = FromManifests([]string{"apiVersion: v1\nkind: Pod\nmetadata: {name: one}\nspec: " + root}, ""); err != nil || list[0].Namespace != "default" {
		t.Fatalf("%+v %v", list, err)
	}
	many := strings.Repeat("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n---\n", maxObjects+1)
	for in, want := range map[string]string{
		"":                                       "no objects",
		"services: {web: {image: a}}":            "not a Kubernetes object",
		"just text":                              "not a Kubernetes object",
		"a: [}":                                  "cannot be read",
		"apiVersion: v1\nkind: Pod":              "no metadata.name",
		"apiVersion: v1\nkind: List\nitems: [a]": "not a Kubernetes object",
		many:                                     "At most 200 objects",
	} {
		if _, err := FromManifests([]string{in}, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.40q: %v", in, err)
		}
	}
	if _, err := FromManifests([]string{"x"}, "Not A Name"); err == nil || !strings.Contains(err.Error(), "namespace") {
		t.Errorf("namespace: %v", err)
	}
}
