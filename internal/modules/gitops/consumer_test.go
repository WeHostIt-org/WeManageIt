package gitops

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/sharedvalues"
)

// asked refuses every handover and notes what it was asked.
func asked(t *testing.T) *[]sharedvalues.Consumer {
	list := &[]sharedvalues.Consumer{}
	sharedvalues.SetHandover(func(_ context.Context, c sharedvalues.Consumer, _ []string) error {
		*list = append(*list, c)
		return errors.New("not agreed")
	})
	t.Cleanup(func() { sharedvalues.SetHandover(nil) })
	return list
}

// TestConsumer: what a repository binds is given out only when that was
// agreed for what the repository says now.
func TestConsumer(t *testing.T) {
	f := setup(t)
	list := asked(t)
	f.m.converge = func(ctx context.Context, _ environments.Environment, _ *environments.TLSCredentials, in containers.CreateInput, _ io.Writer) error {
		return sharedvalues.Handover(ctx, in.Bindings["TOKEN"])
	}
	f.m.deployStack = func(ctx context.Context, _, _ string, _ environments.Environment, _ *environments.TLSCredentials, _ io.Writer) error {
		return sharedvalues.Handover(ctx, "APP_TOKEN")
	}
	var env string
	if err := f.m.DB.QueryRow(context.Background(), `SELECT id::text FROM environments WHERE name='data'`).Scan(&env); err != nil {
		t.Fatal(err)
	}
	// remote: the queue, which starts beside this, ends every other running
	// job it did not start itself.
	var job string
	if err := f.m.DB.QueryRow(context.Background(), `INSERT INTO jobs(id,kind,resource,label,actor_id,actor,state,payload,remote) VALUES(gen_random_uuid(),'resource.sync','sync','production',$1,'admin','running','{}',true) RETURNING id::text`, f.admin.ID).Scan(&job); err != nil {
		t.Fatal(err)
	}
	apply := func(step Step) string {
		t.Helper()
		*list = nil
		step.Action, step.envID, step.key = "update", env, "k"
		done, err := f.m.applyStep(jobs.WithCurrent(context.Background(), job), Sync{ID: "s", Name: "production", RepositoryID: "r"}, nil, step, f.admin, io.Discard)
		if done || err == nil || !strings.Contains(err.Error(), "not agreed") || len(*list) != 1 {
			t.Fatal(done, err, len(*list))
		}
		if c := (*list)[0]; c.Kind != "gitops" || c.User.ID != f.admin.ID {
			t.Fatalf("%+v", c)
		}
		return (*list)[0].Print
	}
	deployment := func(image string) Step {
		return Step{Kind: "deployment", Name: "db", input: containers.CreateInput{Name: "db", Image: image, Bindings: map[string]string{"TOKEN": "APP_TOKEN"}}}
	}
	if first := apply(deployment("a:1")); apply(deployment("a:1")) != first || apply(deployment("b:1")) == first {
		t.Error("a deployment's print is not what decides")
	}
	stack := func(compose string) Step {
		return Step{Kind: "stack", Name: "web", Deploy: true, project: "web", compose: compose}
	}
	if first := apply(stack("services: {}")); apply(stack("services: {}")) != first || apply(stack("services: {a: {}}")) == first {
		t.Error("a Stack's print is not what decides")
	}
}
