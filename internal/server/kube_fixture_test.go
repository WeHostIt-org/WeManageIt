package server

import (
	"encoding/pem"

	"wemanageit/internal/modules/kubernetes/kubefake"
)

// newKubeAPI starts an in-memory Kubernetes API with a shop namespace.
func newKubeAPI(f *infraFixture) *kubefake.Server {
	k := kubefake.New("cluster-token")
	f.t.Cleanup(k.Close)
	k.PutJSON(
		`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"default"}}`,
		`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system"}}`,
		`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"shop"}}`,
		`{"apiVersion":"v1","kind":"Node","metadata":{"name":"node-1","labels":{"node-role.kubernetes.io/control-plane":""}},"status":{"capacity":{"cpu":"4","memory":"8Gi"},"allocatable":{"cpu":"3800m","memory":"7Gi"},"conditions":[{"type":"Ready","status":"True"}],"nodeInfo":{"kubeletVersion":"v1.31.2"}}}`,
	)
	return k
}

// addCluster connects the fake API as a Kubernetes environment.
func (f *infraFixture) addCluster(name string, k *kubefake.Server) string {
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: k.Certificate().Raw}))
	var env struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/environments", map[string]any{"name": name, "kind": "kubernetes", "endpoint": k.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "token": k.Token}}, 200), &env)
	return env.ID
}
