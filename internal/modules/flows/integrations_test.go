package flows

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
)

// fakeResources opens test Connection Resources and counts the audit
// entries Done would write.
type fakeResources struct {
	mu    sync.Mutex
	res   map[string]credentials.Resource
	dsn   string
	opens int
	done  []error
}

func (f *fakeResources) Resource(_ context.Context, use credentials.Use, kinds ...string) (credentials.Resource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.res[use.Credential]
	if !ok {
		return r, errors.New("No such connection resource in this workspace")
	}
	if len(kinds) > 0 && !slices.Contains(kinds, r.Type) {
		return r, fmt.Errorf("Resource %s is a %s resource; this node takes %v", r.Name, r.Type, kinds)
	}
	f.opens++
	return r, nil
}

func (f *fakeResources) Connect(context.Context, credentials.Use, credentials.Resource) (string, string, error) {
	return f.dsn, "", nil
}

func (f *fakeResources) Do(context.Context, credentials.Use, *http.Request) (*http.Response, error) {
	return nil, errors.New("not here")
}
func (f *fakeResources) Describe(context.Context, credentials.Use) (credentials.Info, error) {
	return credentials.Info{}, nil
}
func (f *fakeResources) Done(_ context.Context, _ credentials.Use, err error) {
	f.mu.Lock()
	f.done = append(f.done, err)
	f.mu.Unlock()
}

// runIntegration runs a node with the fake resources, as an administrator
// unless role says otherwise, and writes its audit entries.
func runIntegration(t *testing.T, f *fakeResources, typ string, params map[string]any, role string, in ...Item) ([][]Item, *graphRun, error) {
	t.Helper()
	n := Node{ID: "node", Name: "Node", Type: typ, Parameters: params, Credentials: map[string]string{"credential": "res"}}
	g := &Graph{Nodes: []Node{n}}
	r := testGraphRun(t, g)
	r.actor = platform.User{ID: "u1", Username: "dev", Role: cmpOr(role, "admin")}
	r.m.Resources, r.m.Credentials = f, f
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	inputs := [][]Item{in}
	r.record(&g.Nodes[0], inputs)
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", Inputs: inputs, All: in, creds: &nodeCreds{}}
	out, err := typeOf(typ).Run(context.Background(), c)
	r.credentialsDone(context.Background(), c.creds, err)
	return out, r, err
}

func TestIntegrationCatalogue(t *testing.T) {
	for typ, kinds := range map[string][]string{"core.database": {"postgresql", "mysql", "mssql"}, "core.objectStorage": {"s3"}, "core.sendEmail": {"smtp"}} {
		s := specOf(typ)
		if s.Type != typ || s.Group != "core" || s.Docs == "" || len(s.Credentials) != 1 || !slices.Equal(s.Credentials[0].Types, kinds) {
			t.Fatalf("%s spec: %+v", typ, s)
		}
	}
	// A resource of another kind is refused before anything runs.
	f := &fakeResources{res: map[string]credentials.Resource{"res": {ID: "res", Name: "mail", Type: "smtp"}}}
	if _, _, err := runIntegration(t, f, "core.database", map[string]any{"query": "SELECT 1"}, ""); err == nil {
		t.Fatal("a database node took an smtp resource")
	}
	if p := checkProblems("core.objectStorage", map[string]any{"operation": "getObject"}); p == "" {
		t.Fatal("Object Storage without a bucket or key passed its check")
	}
	if p := checkProblems("core.sendEmail", map[string]any{"to": "a@example.com"}); p == "" {
		t.Fatal("Send Email without a server, subject or body passed its check")
	}
}
