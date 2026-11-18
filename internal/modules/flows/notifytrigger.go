package flows

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Notification Event triggers start graph Flows from a notification
// route's Run Flow step (docs/NOTIFICATIONS.md#run-flow), with the event
// as the run's one item. The route names the Flow; the Flow needs one
// enabled Notification Event trigger, and its runs act as whoever last
// saved it, as WeManageIt Event triggers' do.

// notifyTrigger is the Notification Event trigger node.
type notifyTrigger struct{}

func (notifyTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.notify", Version: 1, Title: "Notification Event", Group: "trigger", Trigger: true, Mode: "once", Docs: "flow-nodes/notification-event.md",
		Description: "Starts the Flow when a notification route's Run Flow step names it, with the event as one item. Runs act as whoever last saved the Flow."}
}
func (notifyTrigger) Ports(*Node) ([]string, []string)  { return nil, mainHandle }
func (notifyTrigger) Check(*Node, func(string, ...any)) {}
func (notifyTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return one(c.input0()), nil
}

// notifyStartsPerMinute is how many runs Run Flow steps may start of one
// Flow a minute, which ends loops of a Flow raising the events that
// start it.
const notifyStartsPerMinute = 30

type notifyWindow struct {
	start time.Time
	n     int
}

var notifyStarts = struct {
	mu sync.Mutex
	by map[string]*notifyWindow
}{by: map[string]*notifyWindow{}}

func notifyAllowed(id string, now time.Time) bool {
	notifyStarts.mu.Lock()
	defer notifyStarts.mu.Unlock()
	w := notifyStarts.by[id]
	if w == nil || now.Sub(w.start) >= time.Minute {
		w = &notifyWindow{start: now}
		notifyStarts.by[id] = w
	}
	w.n++
	return w.n <= notifyStartsPerMinute
}

// ErrNoNotificationTrigger is returned when a Flow has no enabled
// Notification Event trigger.
var ErrNoNotificationTrigger = errors.New("the Flow has no enabled Notification Event trigger; add one and save it")

// StartNotification starts a run of a saved graph Flow at its Notification
// Event trigger, with item (the notification event) as its input. It
// returns the run's execution ID and the Flow's name.
func (m *Module) StartNotification(ctx context.Context, flowID string, item map[string]any) (job, name string, err error) {
	ctx = context.WithoutCancel(ctx)
	f, err := m.load(ctx, "", flowID)
	if err != nil {
		return "", "", err
	}
	if f.Kind != KindGraph || f.Graph == nil {
		return "", f.Name, errors.New("only graph Flows have a Notification Event trigger")
	}
	var trigger *Node
	for i := range f.Graph.Nodes {
		if n := &f.Graph.Nodes[i]; n.Type == "trigger.notify" && !n.Settings.Disabled {
			trigger = n
			break
		}
	}
	if trigger == nil {
		return "", f.Name, ErrNoNotificationTrigger
	}
	if !notifyAllowed(f.ID, time.Now()) {
		return "", f.Name, fmt.Errorf("Run Flow steps started it %d times in the last minute", notifyStartsPerMinute)
	}
	data := map[string]any{}
	for k, v := range item {
		data[k] = v
	}
	data["at"] = time.Now().UTC().Format(time.RFC3339)
	typ, _ := item["type"].(string)
	job, err = m.startOnEvent(ctx, f, *trigger, Event{Type: cmpOrString(typ, "notification")}, data, nil)
	return job, f.Name, err
}

func cmpOrString(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
