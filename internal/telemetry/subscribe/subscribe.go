// Package subscribe listens to message brokers (MQTT, Kafka and NATS) for
// Observe, which keeps the messages as metrics or logs
// (docs/OBSERVABILITY.md#subscriptions). A message is acknowledged once it
// is stored, so a broker that keeps messages sends again what was not.
package subscribe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

// Broker is where to listen.
type Broker struct {
	Kind string // mqtt, kafka or nats
	// Addresses are host:port, one for MQTT.
	Addresses []string
	User      string
	Password  string
	// Token signs in to NATS in place of a user.
	Token string
	TLS   bool
	// SASL is Kafka's sign-in: none, plain, scram-sha-256 or scram-sha-512.
	SASL string
	// Dial connects, checking the address.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// TLSConfig is for tests; ServerName is set for each connection.
	TLSConfig *tls.Config
}

// Options say what to listen to.
type Options struct {
	// Name identifies the listener to the broker, across restarts: MQTT's
	// client ID and Kafka's consumer group. Empty listens for a moment
	// without leaving a trace; Kafka then starts at the latest messages
	// there are.
	Name string
	// Group replaces Name as Kafka's consumer group.
	Group  string
	Topics []Topic
	// FromStart has a new Kafka group begin at the oldest message kept.
	FromStart bool
	// Ready is called once connected and subscribed.
	Ready func()
	// Lost is called with the number of messages a broker without storage
	// had to drop because they were not stored fast enough.
	Lost func(n int)
}

// Message is one message.
type Message struct {
	Topic string
	Key   string
	Body  []byte
	// Labels come from the named parts of the topic.
	Labels map[string]string
	At     time.Time
}

const (
	maxBatch   = 500
	maxMessage = 1 << 20
	gather     = 20 * time.Millisecond
	timeout    = 30 * time.Second
)

// Listen connects and hands messages to handle in batches until ctx ends,
// which is no error, or the connection does. A batch that handle refuses
// ends it too, and is not acknowledged.
func Listen(ctx context.Context, b Broker, o Options, handle func(context.Context, []Message) error) error {
	if len(b.Addresses) == 0 {
		return errors.New("the broker has no address")
	}
	if len(o.Topics) == 0 {
		return errors.New("there is nothing to listen to")
	}
	if o.Ready == nil {
		o.Ready = func() {}
	}
	if o.Lost == nil {
		o.Lost = func(int) {}
	}
	var err error
	switch b.Kind {
	case "mqtt":
		err = listenMQTT(ctx, b, o, handle)
	case "kafka":
		err = listenKafka(ctx, b, o, handle)
	case "nats":
		err = listenNATS(ctx, b, o, handle)
	default:
		err = fmt.Errorf("unknown broker kind %q", b.Kind)
	}
	if ctx.Err() != nil {
		return nil
	}
	return b.scrub(err)
}

// scrub hides the credentials in a client's error.
func (b Broker) scrub(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, s := range []string{b.Password, b.Token} {
		if len(s) >= 4 {
			msg = strings.ReplaceAll(msg, s, "[REDACTED]")
		}
	}
	return errors.New(msg)
}

// dial connects to an address, with TLS when the broker uses it.
func (b Broker) dial(ctx context.Context, network, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, err := b.Dial(ctx, network, address)
	if err != nil || !b.TLS {
		return c, err
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		c.Close()
		return nil, err
	}
	cfg := b.tls(host)
	t := tls.Client(c, cfg)
	if err := t.HandshakeContext(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return t, nil
}

func (b Broker) tls(host string) *tls.Config {
	cfg := &tls.Config{}
	if b.TLSConfig != nil {
		cfg = b.TLSConfig.Clone()
	}
	cfg.MinVersion, cfg.ServerName = tls.VersionTLS12, host
	return cfg
}

// DefaultPort is a broker kind's usual port.
func DefaultPort(kind string, tls bool) int {
	switch kind {
	case "mqtt":
		if tls {
			return 8883
		}
		return 1883
	case "kafka":
		return 9092
	}
	return 4222
}

// ParseAddresses reads host or host:port entries, separated by commas or
// spaces.
func ParseAddresses(kind, text string, tls bool) ([]string, error) {
	out := []string{}
	for _, a := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		if i := strings.Index(a, "://"); i >= 0 {
			return nil, fmt.Errorf("%s: give host:port, without %s", a, a[:i+3])
		}
		host, port, err := net.SplitHostPort(a)
		if err != nil {
			host, port = strings.Trim(a, "[]"), strconv.Itoa(DefaultPort(kind, tls))
		}
		n, err := strconv.Atoi(port)
		if host == "" || strings.ContainsAny(host, "/?#@") || err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("%s is not host:port", a)
		}
		out = append(out, net.JoinHostPort(host, port))
	}
	switch {
	case len(out) == 0:
		return nil, errors.New("give the broker's address")
	case kind == "mqtt" && len(out) > 1:
		return nil, errors.New("MQTT takes one address")
	case len(out) > 20:
		return nil, errors.New("give up to 20 addresses")
	}
	return out, nil
}

// Topic is a topic filter whose variable parts may have names, such as
// factory/{line}/{machine}/state. Each name becomes a label.
type Topic struct {
	Text   string
	Filter string // as the broker reads it
	parts  []string
	sep    string
}

var partName = regexp.MustCompile(`^\{([a-zA-Z_][a-zA-Z0-9_]*)\}$`)

// ParseTopic reads a topic (MQTT, Kafka) or subject (NATS).
func ParseTopic(kind, text string) (Topic, error) {
	text = strings.TrimSpace(text)
	t := Topic{Text: text, Filter: text}
	if text == "" || len(text) > 1024 || strings.ContainsAny(text, "\x00\r\n") {
		return t, errors.New("a topic has 1 to 1,024 characters")
	}
	one, rest := "+", "#"
	switch kind {
	case "kafka":
		if len(text) > 249 || !kafkaTopic.MatchString(text) {
			return t, fmt.Errorf("%s is not a Kafka topic: letters, digits, dots, dashes and underscores", text)
		}
		return t, nil
	case "mqtt":
		t.sep = "/"
	case "nats":
		t.sep, one, rest = ".", "*", ">"
		if strings.ContainsAny(text, " \t") {
			return t, fmt.Errorf("%s: a subject has no spaces", text)
		}
	}
	t.parts = strings.Split(text, t.sep)
	filter := slices.Clone(t.parts)
	seen := map[string]bool{}
	for i, p := range t.parts {
		switch m := partName.FindStringSubmatch(p); {
		case m != nil:
			if seen[m[1]] || model.Reserved(m[1]) || m[1] == model.MetricName {
				return t, fmt.Errorf("%s: %s cannot be used as a label, or is there twice", text, p)
			}
			seen[m[1]] = true
			filter[i] = one
		case strings.ContainsAny(p, "{}"):
			return t, fmt.Errorf("%s: write {name} for a whole part, with letters, digits and underscores", text)
		case p == rest && i != len(t.parts)-1:
			return t, fmt.Errorf("%s: %s goes at the end", text, rest)
		case p != one && p != rest && strings.ContainsAny(p, one+rest):
			return t, fmt.Errorf("%s: %s and %s stand for a whole part", text, one, rest)
		case p == "" && kind == "nats":
			return t, fmt.Errorf("%s: a part is empty", text)
		}
	}
	t.Filter = strings.Join(filter, t.sep)
	return t, nil
}

var kafkaTopic = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// labels reads the named parts of a topic, when the filter matches it.
func (t Topic) labels(topic string) (map[string]string, bool) {
	if t.sep == "" {
		return nil, t.Text == topic
	}
	parts := strings.Split(topic, t.sep)
	out := map[string]string{}
	for i, p := range t.parts {
		// MQTT's # also matches the level above it.
		if t.sep == "/" && p == "#" {
			return out, len(parts) >= i
		}
		if i >= len(parts) {
			return nil, false
		}
		switch {
		case t.sep == "." && p == ">":
			return out, true
		case p == "+" && t.sep == "/", p == "*" && t.sep == ".":
		case strings.HasPrefix(p, "{"):
			out[p[1:len(p)-1]] = parts[i]
		case p != parts[i]:
			return nil, false
		}
	}
	return out, len(parts) == len(t.parts)
}

// Labels are the named parts of a message's topic, from the first of the
// topics that matches it; false when none does.
func Labels(topics []Topic, topic string) (map[string]string, bool) {
	for _, t := range topics {
		if l, ok := t.labels(topic); ok {
			if t.sep == "" {
				l = map[string]string{"topic": topic}
			}
			return l, true
		}
	}
	return nil, false
}

// pending is a message, and what acknowledges it.
type pending struct {
	Message
	ack func()
}

// batches gathers messages that arrive one at a time, has handle take them
// together and then acknowledges them.
func batches(ctx context.Context, in <-chan pending, failed <-chan error, handle func(context.Context, []Message) error) error {
	for {
		var list []pending
		select {
		case <-ctx.Done():
			return nil
		case err := <-failed:
			return err
		case p := <-in:
			list = append(list, p)
		}
		wait := time.NewTimer(gather)
	more:
		for len(list) < maxBatch {
			select {
			case p := <-in:
				list = append(list, p)
			case <-wait.C:
				break more
			case <-ctx.Done():
				wait.Stop()
				return nil
			}
		}
		wait.Stop()
		msgs := make([]Message, 0, len(list))
		for _, p := range list {
			if len(p.Body) <= maxMessage {
				msgs = append(msgs, p.Message)
			}
		}
		if len(msgs) > 0 {
			if err := handle(ctx, msgs); err != nil {
				return err
			}
		}
		for _, p := range list {
			if p.ack != nil {
				p.ack()
			}
		}
	}
}

func fail(failed chan<- error, err error) {
	select {
	case failed <- err:
	default:
	}
}
