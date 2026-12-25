package triggers

import (
	"context"
	"errors"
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

// TestConsumer: a trigger's credentials go to the service its settings name.
func TestConsumer(t *testing.T) {
	list := asked(t)
	for _, broker := range []string{"a.example.com", "a.example.com", "b.example.com"} {
		if _, err := (&Module{}).secret(context.Background(), Trigger{ID: "t", Name: "orders", Kind: "mqtt", Secret: "MQTT", Config: map[string]any{"broker": broker}}); err == nil || err.Error() != "not agreed" {
			t.Fatal(err)
		}
	}
	if l := *list; len(l) != 3 || l[0].Kind != "trigger" || l[0].Print != l[1].Print || l[0].Print == l[2].Print {
		t.Fatalf("%+v", l)
	}
}
