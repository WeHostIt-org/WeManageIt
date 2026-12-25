package backuppolicies

import (
	"context"
	"errors"
	"strings"
	"testing"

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

// TestConsumer: a repository's shared values go to its address.
func TestConsumer(t *testing.T) {
	list := asked(t)
	for _, url := range []string{"rest:https://a.example.com/", "rest:https://a.example.com/", "rest:https://b.example.com/"} {
		if _, err := (&Module{}).draftDestination(context.Background(), "", RepositoryInput{Name: "offsite", Kind: "restic", URL: url, PasswordSecret: "RESTIC"}); err == nil || !strings.Contains(err.Error(), "not agreed") {
			t.Fatal(err)
		}
	}
	if l := *list; len(l) != 3 || l[0].Kind != "backup" || l[0].Print != l[1].Print || l[0].Print == l[2].Print {
		t.Fatalf("%+v", l)
	}
}
