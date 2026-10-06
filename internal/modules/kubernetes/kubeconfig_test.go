package kubernetes

import (
	"encoding/base64"
	"strings"
	"testing"
)

const sample = `apiVersion: v1
kind: Config
current-context: prod
clusters:
- name: prod-cluster
  cluster:
    server: https://k8s.example.com:6443
    certificate-authority-data: %CA%
- name: lab
  cluster:
    server: https://lab.example.com
    insecure-skip-tls-verify: true
- name: files
  cluster:
    server: https://files.example.com
    certificate-authority: /home/me/ca.crt
users:
- name: deployer
  user:
    token: abc.def.ghi
- name: admin-cert
  user:
    client-certificate-data: %CERT%
    client-key-data: %KEY%
- name: eks
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1beta1
      command: aws
- name: basic
  user:
    username: admin
    password: secret
contexts:
- name: prod
  context: {cluster: prod-cluster, user: deployer, namespace: apps}
- name: prod-cert
  context: {cluster: prod-cluster, user: admin-cert}
- name: lab
  context: {cluster: lab, user: deployer}
- name: files
  context: {cluster: files, user: deployer}
- name: eks
  context: {cluster: prod-cluster, user: eks}
- name: basic
  context: {cluster: prod-cluster, user: basic}
- name: orphan
  context: {cluster: gone, user: deployer}
`

func TestKubeconfigContexts(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	raw := strings.NewReplacer("%CA%", b64("CA PEM"), "%CERT%", b64("CERT PEM"), "%KEY%", b64("KEY PEM")).Replace(sample)
	list, err := Contexts(raw)
	if err != nil || len(list) != 7 {
		t.Fatalf("%v %v", list, err)
	}
	problems := map[string]string{}
	for _, c := range list {
		problems[c.Name] = c.Problem
	}
	for name, want := range map[string]string{
		"prod": "", "prod-cert": "", "lab": "insecure-skip-tls-verify", "files": "file path",
		"eks": "exec or auth-provider plugin", "basic": "Basic authentication", "orphan": "Cluster gone",
	} {
		if (want == "") != (problems[name] == "") || !strings.Contains(problems[name], want) {
			t.Errorf("%s: problem %q, want %q", name, problems[name], want)
		}
	}
	k, _ := parse(raw)
	c, server, creds, err := k.resolve("prod")
	if err != nil || server != "https://k8s.example.com:6443" || creds.CA != "CA PEM" || creds.Token != "abc.def.ghi" || c.Auth != "token" || !c.Current || c.Namespace != "apps" {
		t.Fatalf("prod: %+v %s %+v %v", c, server, creds, err)
	}
	if _, _, creds, err = k.resolve("prod-cert"); err != nil || creds.Certificate != "CERT PEM" || creds.Key != "KEY PEM" || creds.Token != "" {
		t.Fatalf("certificate: %+v %v", creds, err)
	}
	for _, bad := range []string{"", "not: [yaml", "apiVersion: v1\ncontexts: []\n", strings.Repeat("x", 2<<20)} {
		if _, err := Contexts(bad); err == nil {
			t.Errorf("accepted %.30q", bad)
		}
	}
}

func TestQuantities(t *testing.T) {
	for q, want := range map[string]int64{"8Gi": 8 << 30, "16384Mi": 16 << 30, "16777216Ki": 16 << 30, "2G": 2e9, "1e9": 1e9, "1000": 1000, "junk": 0} {
		if got := bytes(q); got != want {
			t.Errorf("bytes(%s) = %d, want %d", q, got, want)
		}
	}
	for q, want := range map[string]float64{"4": 4, "3800m": 3.8, "500m": 0.5} {
		if got := cpu(q); got != want {
			t.Errorf("cpu(%s) = %v", q, got)
		}
	}
}
