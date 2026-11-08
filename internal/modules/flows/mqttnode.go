package flows

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// The MQTT node publishes items to a topic of an MQTT 3.1.1 broker; the
// MQTT Trigger subscribes to topic filters with a persistent session and
// acknowledges each message once its run is queued, so the broker sends
// the others (QoS 1 and 2) again on the next connection. Both use paho
// with an mqtt Connection Resource.

func init() {
	registerNode(mqttNode{})
	registerNode(mqttTrigger{})
	protocolTypes["core.mqtt"] = true
}

const (
	defaultMQTTTimeout = 30
	maxMQTTTimeout     = 300
	maxMQTTTopics      = 50
	// mqttQueue bounds the messages the trigger holds before it runs them.
	mqttQueue = 100
)

var mqttQoS = []string{"0", "1", "2"}

// mqttClient makes a client for the node's mqtt resource. A clientID of
// "" is a random one, with a clean session.
func (c *NodeCall) mqttClient(ctx context.Context, timeout time.Duration, clientID string, setup func(*mqtt.ClientOptions)) (mqtt.Client, *protoRes, error) {
	p, err := c.openProto(ctx, "mqtt")
	if err != nil {
		return nil, nil, err
	}
	host, port, err := p.address(1883)
	if err != nil {
		return nil, p, err
	}
	clean := clientID == ""
	if clean {
		b := make([]byte, 10)
		rand.Read(b)
		clientID = "wmi-" + hex.EncodeToString(b)[:19]
	}
	timeout = min(timeout, 30*time.Second)
	dial := p.dialHosts(ctx, []string{host}, timeout, p.flag("tls"))
	opts := mqtt.NewClientOptions().AddBroker("tcp://" + hostPort(host, port)).SetClientID(clientID).SetCleanSession(clean).
		SetAutoReconnect(false).SetConnectRetry(false).SetConnectTimeout(timeout).SetWriteTimeout(timeout).SetKeepAlive(30 * time.Second).
		SetCustomOpenConnectionFn(func(u *url.URL, _ mqtt.ClientOptions) (net.Conn, error) { return dial(ctx, "tcp", u.Host) })
	if user := p.text("user"); user != "" {
		opts.SetUsername(user).SetPassword(p.text("password"))
	}
	if setup != nil {
		setup(opts)
	}
	cl := mqtt.NewClient(opts)
	tok := cl.Connect()
	if !waitToken(ctx, tok, timeout) {
		cl.Disconnect(0)
		return nil, p, fmt.Errorf("could not connect to %s: timed out", p.Name)
	}
	if err := tok.Error(); err != nil {
		return nil, p, p.scrub(fmt.Errorf("could not connect to %s: %w", p.Name, err))
	}
	return cl, p, nil
}

// waitToken waits for a token until timeout or ctx ends.
func waitToken(ctx context.Context, tok mqtt.Token, timeout time.Duration) bool {
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-tok.Done():
		return true
	case <-ctx.Done():
	case <-t.C:
	}
	return false
}

// mqttTopicName checks a topic to publish to: no wildcards.
func mqttTopicName(t string) error {
	switch {
	case t == "":
		return errors.New("name the topic")
	case len(t) > 65535 || !utf8.ValidString(t):
		return fmt.Errorf("topic %q is not valid", t)
	case strings.ContainsAny(t, "+#\x00"):
		return fmt.Errorf("topic %q has a wildcard: publish to one topic", t)
	}
	return nil
}

// mqttFilter checks a topic filter: + stands for one whole level, and #
// for the rest, as the last level.
func mqttFilter(f string) error {
	if f == "" || len(f) > 65535 || !utf8.ValidString(f) || strings.ContainsRune(f, 0) {
		return fmt.Errorf("topic filter %q is not valid", f)
	}
	levels := strings.Split(f, "/")
	for i, l := range levels {
		if strings.Contains(l, "#") && (l != "#" || i != len(levels)-1) {
			return fmt.Errorf("topic filter %q: # is a whole level, the last one", f)
		}
		if strings.Contains(l, "+") && l != "+" {
			return fmt.Errorf("topic filter %q: + is a whole level", f)
		}
	}
	return nil
}

// qosParam reads a QoS parameter, def when missing.
func qosParam(v any, def byte) (byte, error) {
	switch s := strings.TrimSpace(fmt.Sprint(v)); s {
	case "<nil>", "":
		return def, nil
	case "0", "1", "2":
		return s[0] - '0', nil
	default:
		return 0, fmt.Errorf("QoS is 0, 1 or 2, not %s", s)
	}
}

// --- MQTT --------------------------------------------------------------------

type mqttNode struct{}

func (mqttNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.mqtt", Version: 1, Title: "MQTT", Group: "core", Mode: "once", Icon: "message-square", Docs: "flow-nodes/mqtt.md",
		Description: "Publishes each item as a message to an MQTT topic.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "MQTT broker", Types: []string{"mqtt"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "topic", Label: "Topic", Type: "string", Required: true},
			{Name: "message", Label: "Message", Type: "string", Description: "Text is sent as it is, and other values as JSON. Empty sends the item as JSON."},
			{Name: "qos", Label: "QoS", Type: "options", Options: mqttQoS, Default: "1", Choices: []Choice{
				{Value: "0", Label: "0: at most once"}, {Value: "1", Label: "1: at least once"}, {Value: "2", Label: "2: exactly once"}}},
			{Name: "retain", Label: "Retain", Type: "boolean", Default: false, Description: "The broker keeps the message as the topic's last, for new subscribers."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultMQTTTimeout, Description: "For the whole node run, up to 300.", Advanced: true},
		}}
}

func (mqttNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (mqttNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "qos", mqttQoS, problem)
	if credentialRef(n, "credential") == "" {
		problem("choose the MQTT broker")
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxMQTTTimeout) {
		problem("a timeout is 1 to %d seconds", maxMQTTTimeout)
	}
	if topic := paramString(n, "topic"); !strings.Contains(topic, "{{") {
		if err := mqttTopicName(topic); err != nil {
			problem("%s", err.Error())
		}
	}
}

func (mqttNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	timeout := timeoutParam(c.Node, defaultMQTTTimeout, maxMQTTTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	type message struct {
		topic   string
		qos     byte
		retain  bool
		payload []byte
	}
	msgs := make([]message, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		m := message{topic: str(p["topic"]), retain: p["retain"] == true}
		if err := mqttTopicName(m.topic); err != nil {
			return nil, itemError(len(in), i, err)
		}
		if m.qos, err = qosParam(p["qos"], 1); err != nil {
			return nil, itemError(len(in), i, err)
		}
		msg := p["message"]
		if s, ok := msg.(string); msg == nil || ok && s == "" {
			msg = it.JSON
		}
		if m.payload, err = encodePayload(msg); err != nil {
			return nil, itemError(len(in), i, err)
		}
		if len(m.payload) > maxItemBytes {
			return nil, itemError(len(in), i, fmt.Errorf("the message is %d bytes, more than %d", len(m.payload), maxItemBytes))
		}
		msgs = append(msgs, m)
	}
	cl, res, err := c.mqttClient(ctx, timeout, "", nil)
	if err != nil {
		return nil, err
	}
	defer cl.Disconnect(250)
	toks := make([]mqtt.Token, len(msgs))
	for i, m := range msgs {
		toks[i] = cl.Publish(m.topic, m.qos, m.retain, m.payload)
	}
	sent := 0
	for i, tok := range toks {
		if !waitToken(ctx, tok, time.Until(deadlineOf(ctx))) {
			err = itemError(len(msgs), i, errors.New("the broker did not acknowledge the message in time"))
			break
		}
		if err = tok.Error(); err != nil {
			err = itemError(len(msgs), i, err)
			break
		}
		sent++
	}
	err = res.scrub(err)
	c.r.changed(ctx, c, "mqtt.publish", res.ID, err, map[string]any{"resource": res.Name, "messages": sent, "failed": len(msgs) - sent})
	if err != nil {
		return nil, fmt.Errorf("%s: %d of %d messages published: %w", res.Name, sent, len(msgs), err)
	}
	out := make([]Item, len(msgs))
	for i, m := range msgs {
		out[i] = Item{JSON: map[string]any{"topic": m.topic, "qos": m.qos, "retained": m.retain}, PairedItem: []Pair{{Item: i}}}
	}
	c.Logf("%d message(s) published to %s", len(msgs), res.Name)
	return one(out), nil
}

// deadlineOf is ctx's deadline; the node's ctx always has one.
func deadlineOf(ctx context.Context) time.Time {
	if d, ok := ctx.Deadline(); ok {
		return d
	}
	return time.Now().Add(defaultMQTTTimeout * time.Second)
}

// --- MQTT Trigger ------------------------------------------------------------

type mqttTrigger struct{}

func (mqttTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.mqtt", Version: 1, Title: "MQTT Trigger", Group: "trigger", Trigger: true, Mode: "once", Icon: "message-square", Docs: "flow-nodes/mqtt-trigger.md",
		Description: "Subscribes to MQTT topics and starts a run for each message, acknowledging it once the run is queued.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "MQTT broker", Types: []string{"mqtt"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "topics", Label: "Topics", Type: "fieldList", Required: true, Description: "Topic filters: + stands for one level and # for the rest, such as sensors/+/temperature."},
			{Name: "qos", Label: "QoS", Type: "options", Options: mqttQoS, Default: "1", Description: "The most the broker uses to send messages: 1 and 2 keep messages for the trigger while it reconnects.",
				Choices: []Choice{{Value: "0", Label: "0: at most once"}, {Value: "1", Label: "1: at least once"}, {Value: "2", Label: "2: exactly once"}}},
			{Name: "parseJSON", Label: "Parse JSON", Type: "boolean", Default: true, Description: "Read messages that hold JSON as JSON, rather than as text."},
		}}
}

func (mqttTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }

func (mqttTrigger) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "qos", mqttQoS, problem)
	if credentialRef(n, "credential") == "" {
		problem("choose the MQTT broker")
	}
	topics := splitList(n.Parameters["topics"])
	if len(topics) == 0 {
		problem("name a topic")
	}
	if len(topics) > maxMQTTTopics {
		problem("at most %d topics", maxMQTTTopics)
	}
	for _, t := range topics {
		if err := mqttFilter(t); err != nil && !strings.Contains(t, "{{") {
			problem("%s", err.Error())
		}
	}
}

func (mqttTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return listenerTrigger(c), nil
}

func (mqttTrigger) listen(ctx context.Context, l *listenCall) error {
	p, err := l.Params()
	if err != nil {
		return err
	}
	topics := splitList(p["topics"])
	if len(topics) == 0 || len(topics) > maxMQTTTopics {
		return fmt.Errorf("name 1 to %d topics", maxMQTTTopics)
	}
	qos, err := qosParam(p["qos"], 1)
	if err != nil {
		return err
	}
	filters := map[string]byte{}
	for _, t := range topics {
		if err := mqttFilter(t); err != nil {
			return err
		}
		filters[t] = qos
	}
	parse := p["parseJSON"] != false
	// The session is the listener's, so the broker keeps its subscriptions
	// and unacknowledged messages between connections.
	sum := sha256.Sum256([]byte("wemanageit-flows/" + l.key))
	clientID := "wmi-" + hex.EncodeToString(sum[:])[:19]
	msgs := make(chan mqtt.Message, mqttQueue)
	done := make(chan struct{})
	defer close(done)
	lost := make(chan error, 1)
	handle := func(_ mqtt.Client, m mqtt.Message) {
		// The session may still hold subscriptions from before the topics
		// were edited: their messages are acknowledged and dropped.
		if !slices.ContainsFunc(topics, func(f string) bool { return mqttMatch(f, m.Topic()) }) {
			m.Ack()
			return
		}
		select {
		case msgs <- m:
		case <-done:
		}
	}
	cl, res, err := l.mqttClient(ctx, 30*time.Second, clientID, func(o *mqtt.ClientOptions) {
		o.SetOrderMatters(true).SetAutoAckDisabled(true).SetDefaultPublishHandler(handle).
			SetConnectionLostHandler(func(_ mqtt.Client, err error) {
				select {
				case lost <- err:
				default:
				}
			})
	})
	if err != nil {
		return err
	}
	defer cl.Disconnect(250)
	if err := mqttSubscribe(ctx, cl, filters, handle); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return res.scrub(err)
	}
	l.connected()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-lost:
			return res.scrub(fmt.Errorf("the connection was lost: %w", err))
		case m := <-msgs:
			it := map[string]any{"topic": m.Topic(), "payload": decodePayload(m.Payload(), parse), "qos": m.Qos(), "retained": m.Retained(), "duplicate": m.Duplicate()}
			if err := l.emit(ctx, it); err != nil {
				// Unacknowledged, the broker sends a QoS 1 or 2 message
				// again on the next connection.
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			m.Ack()
		}
	}
}

// mqttSubscribe subscribes to the filters and checks the broker granted
// each one.
func mqttSubscribe(ctx context.Context, cl mqtt.Client, filters map[string]byte, handle mqtt.MessageHandler) error {
	for attempt := 1; ; attempt++ {
		tok := cl.SubscribeMultiple(filters, handle)
		if !waitToken(ctx, tok, 30*time.Second) {
			return errors.New("the broker did not answer the subscription")
		}
		if err := tok.Error(); err != nil {
			return fmt.Errorf("could not subscribe: %w", err)
		}
		st, ok := tok.(*mqtt.SubscribeToken)
		if !ok {
			return nil
		}
		retry := false
		for f, granted := range st.Result() {
			switch {
			case granted == 0x91 && attempt < 3:
				// Some brokers refuse a packet ID they use for a message
				// they are sending again; the next try has another.
				retry = true
			case granted >= 0x80: // 0x80 in MQTT 3.1.1; some brokers send 5.0 reason codes
				return fmt.Errorf("the broker refused the subscription to %s (code 0x%x)", f, granted)
			}
		}
		if !retry {
			return nil
		}
	}
}

// mqttMatch reports whether a topic matches a filter. Topics starting
// with $ match only filters that name that first level.
func mqttMatch(filter, topic string) bool {
	f, t := strings.Split(filter, "/"), strings.Split(topic, "/")
	if strings.HasPrefix(topic, "$") && (f[0] == "+" || f[0] == "#") {
		return false
	}
	for i, l := range f {
		switch {
		case l == "#":
			return true
		case i >= len(t):
			return false
		case l != "+" && l != t[i]:
			return false
		}
	}
	return len(f) == len(t)
}
