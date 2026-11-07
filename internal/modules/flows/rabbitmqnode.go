package flows

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// The RabbitMQ node publishes items to an exchange of an AMQP 0-9-1
// broker, with publisher confirms; the RabbitMQ Trigger consumes a queue,
// acknowledging each message once its run is queued and returning it to
// the queue when its run cannot start. Both use amqp091-go with an amqp
// Connection Resource.

func init() {
	registerNode(rabbitmqNode{})
	registerNode(rabbitmqTrigger{})
	protocolTypes["core.rabbitmq"] = true
}

const (
	defaultAMQPTimeout = 30
	maxAMQPTimeout     = 300
	defaultPrefetch    = 10
	maxPrefetch        = 1000
	// maxAMQPName bounds exchange, queue and routing key names (AMQP short strings).
	maxAMQPName = 255
)

// amqpMessage is a message the node publishes.
type amqpMessage struct {
	Exchange, RoutingKey string
	amqp.Publishing
}

// amqpSession is a connection and channel to a broker; tests replace
// amqpOpen with a fake.
type amqpSession interface {
	// Publish publishes the messages, mandatory, and waits for the broker
	// to confirm them; it returns how many no queue took.
	Publish(ctx context.Context, msgs []amqpMessage) (returned int, err error)
	// Consume consumes a queue, unacknowledged, with a prefetch count.
	Consume(ctx context.Context, queue string, prefetch int) (<-chan amqp.Delivery, error)
	// Closed says why the broker closed the connection or channel, if it did.
	Closed() error
	Close() error
}

var amqpOpen = openAMQP

// amqpSession opens a session to the node's amqp resource.
func (c *NodeCall) amqpSession(ctx context.Context, timeout time.Duration) (amqpSession, *protoRes, error) {
	p, err := c.openProto(ctx, "amqp")
	if err != nil {
		return nil, nil, err
	}
	s, err := amqpOpen(ctx, p, timeout)
	if err != nil {
		return nil, p, p.scrub(fmt.Errorf("could not connect to %s: %w", p.Name, err))
	}
	return s, p, nil
}

// openAMQP connects to the resource's broker through the probe guard.
func openAMQP(ctx context.Context, p *protoRes, timeout time.Duration) (amqpSession, error) {
	host, port, err := p.address(5672)
	if err != nil {
		return nil, err
	}
	timeout = min(timeout, 30*time.Second)
	cfg := amqp.Config{Vhost: cmpOr(p.text("vhost"), "/"), Heartbeat: 10 * time.Second, Locale: "en_US",
		Properties: amqp.Table{"connection_name": "WeManageIt Flows", "product": "WeManageIt"}}
	if user := p.text("user"); user != "" {
		cfg.SASL = []amqp.Authentication{&amqp.PlainAuth{Username: user, Password: p.text("password")}}
	}
	dial := p.dialHosts(ctx, []string{host}, timeout, false)
	cfg.Dial = func(network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		// For the TLS and AMQP handshakes: amqp091 clears it once open.
		if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	}
	scheme := "amqp"
	if p.flag("tls") {
		scheme, cfg.TLSClientConfig = "amqps", p.tls(host)
	}
	conn, err := amqp.DialConfig(scheme+"://"+hostPort(host, port)+"/", cfg)
	if err != nil {
		return nil, err
	}
	ch, err := conn.Channel()
	if err != nil {
		conn.Close()
		return nil, err
	}
	s := &brokerAMQP{conn: conn, ch: ch, closed: make(chan *amqp.Error, 1)}
	ch.NotifyClose(s.closed)
	return s, nil
}

type brokerAMQP struct {
	conn   *amqp.Connection
	ch     *amqp.Channel
	closed chan *amqp.Error
}

func (s *brokerAMQP) Publish(ctx context.Context, msgs []amqpMessage) (int, error) {
	if err := s.ch.Confirm(false); err != nil {
		return 0, err
	}
	// The broker returns an unroutable message before it confirms it, so
	// once every message is confirmed, every return is in the channel.
	returns := s.ch.NotifyReturn(make(chan amqp.Return, len(msgs)))
	confirms := make([]*amqp.DeferredConfirmation, 0, len(msgs))
	for i, m := range msgs {
		dc, err := s.ch.PublishWithDeferredConfirmWithContext(ctx, m.Exchange, m.RoutingKey, true, false, m.Publishing)
		if err != nil {
			return 0, itemError(len(msgs), i, err)
		}
		confirms = append(confirms, dc)
	}
	for i, dc := range confirms {
		ok, err := dc.WaitContext(ctx)
		if err != nil {
			return 0, err
		}
		if !ok {
			return 0, itemError(len(msgs), i, errors.New("the broker refused the message"))
		}
	}
	n := 0
	for {
		select {
		case <-returns:
			n++
		default:
			return n, nil
		}
	}
}

func (s *brokerAMQP) Consume(ctx context.Context, queue string, prefetch int) (<-chan amqp.Delivery, error) {
	if err := s.ch.Qos(prefetch, 0, false); err != nil {
		return nil, err
	}
	return s.ch.ConsumeWithContext(ctx, queue, "", false, false, false, false, nil)
}

func (s *brokerAMQP) Closed() error {
	select {
	case err, ok := <-s.closed:
		if ok && err != nil {
			return err
		}
	default:
	}
	return nil
}

func (s *brokerAMQP) Close() error { return s.conn.Close() }

// --- RabbitMQ ----------------------------------------------------------------

type rabbitmqNode struct{}

func (rabbitmqNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.rabbitmq", Version: 1, Title: "RabbitMQ", Group: "core", Mode: "once", Icon: "message-square", Docs: "flow-nodes/rabbitmq.md",
		Description: "Publishes each item as a message to a RabbitMQ or other AMQP 0-9-1 exchange, and waits for the broker to confirm it.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "RabbitMQ", Types: []string{"amqp"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "exchange", Label: "Exchange", Type: "string", Description: "Empty publishes to the default exchange, where the routing key is a queue's name."},
			{Name: "routingKey", Label: "Routing key", Type: "string"},
			{Name: "message", Label: "Message", Type: "string", Description: "Text is sent as it is, and other values as JSON. Empty sends the item as JSON."},
			keyValueSpec("headers", "Headers", nil),
			{Name: "contentType", Label: "Content type", Type: "string", Description: "Empty sends application/json for JSON and text/plain for text.", Advanced: true},
			{Name: "persistent", Label: "Persistent", Type: "boolean", Default: true, Description: "Durable queues keep the message when the broker restarts.", Advanced: true},
			{Name: "mandatory", Label: "Fail when unrouted", Type: "boolean", Default: true, Description: "Fail when no queue takes a message.", Advanced: true},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultAMQPTimeout, Description: "For the whole node run, up to 300.", Advanced: true},
		}}
}

func (rabbitmqNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (rabbitmqNode) Check(n *Node, problem func(string, ...any)) {
	if credentialRef(n, "credential") == "" {
		problem("choose the broker")
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxAMQPTimeout) {
		problem("a timeout is 1 to %d seconds", maxAMQPTimeout)
	}
	ex, key := paramString(n, "exchange"), paramString(n, "routingKey")
	if strings.TrimSpace(ex) == "" && strings.TrimSpace(key) == "" {
		problem("name the exchange or, for the default exchange, the queue as the routing key")
	}
	if len(ex) > maxAMQPName || len(key) > maxAMQPName {
		problem("an exchange or routing key is at most %d bytes", maxAMQPName)
	}
}

func (rabbitmqNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	timeout := timeoutParam(c.Node, defaultAMQPTimeout, maxAMQPTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	msgs := make([]amqpMessage, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		m := amqpMessage{Exchange: strings.TrimSpace(str(p["exchange"])), RoutingKey: str(p["routingKey"])}
		if m.Exchange == "" && m.RoutingKey == "" {
			return nil, itemError(len(in), i, errors.New("name the exchange or the routing key"))
		}
		if len(m.Exchange) > maxAMQPName || len(m.RoutingKey) > maxAMQPName {
			return nil, itemError(len(in), i, fmt.Errorf("an exchange or routing key is at most %d bytes", maxAMQPName))
		}
		msg := p["message"]
		if s, ok := msg.(string); msg == nil || ok && s == "" {
			msg = it.JSON
		}
		if m.Body, err = encodePayload(msg); err != nil {
			return nil, itemError(len(in), i, err)
		}
		if len(m.Body) > maxItemBytes {
			return nil, itemError(len(in), i, fmt.Errorf("the message is %d bytes, more than %d", len(m.Body), maxItemBytes))
		}
		m.ContentType = strings.TrimSpace(str(p["contentType"]))
		if m.ContentType == "" {
			m.ContentType = "application/json"
			if _, text := msg.(string); text {
				m.ContentType = "text/plain"
			}
		}
		if p["persistent"] != false {
			m.DeliveryMode = amqp.Persistent
		}
		m.Timestamp = time.Now().UTC().Truncate(time.Second)
		for _, h := range listRows(p["headers"]) {
			if name := strings.TrimSpace(str(h["name"])); name != "" {
				if m.Headers == nil {
					m.Headers = amqp.Table{}
				}
				m.Headers[name] = str(h["value"])
			}
		}
		msgs = append(msgs, m)
	}
	s, res, err := c.amqpSession(ctx, timeout)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	returned, err := s.Publish(ctx, msgs)
	if err == nil && returned > 0 && c.Node.Parameters["mandatory"] != false {
		err = fmt.Errorf("no queue took %d of the %d messages: check the exchange, routing key and bindings", returned, len(msgs))
	}
	if err != nil {
		err = res.scrub(amqpReason(s.Closed(), err))
	}
	c.r.changed(ctx, c, "rabbitmq.publish", res.ID, err, map[string]any{"resource": res.Name, "messages": len(msgs), "unrouted": returned})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", res.Name, err)
	}
	out := make([]Item, len(msgs))
	for i, m := range msgs {
		out[i] = Item{JSON: map[string]any{"exchange": m.Exchange, "routingKey": m.RoutingKey}, PairedItem: []Pair{{Item: i}}}
	}
	c.Logf("%d message(s) published to %s", len(msgs), res.Name)
	return one(out), nil
}

// amqpReason is the broker's reason for closing, when it gave one, else err.
func amqpReason(closed, err error) error {
	if closed != nil {
		return fmt.Errorf("%w (%v)", err, closed)
	}
	return err
}

// --- RabbitMQ Trigger --------------------------------------------------------

type rabbitmqTrigger struct{}

func (rabbitmqTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.rabbitmq", Version: 1, Title: "RabbitMQ Trigger", Group: "trigger", Trigger: true, Mode: "once", Icon: "message-square", Docs: "flow-nodes/rabbitmq-trigger.md",
		Description: "Consumes a RabbitMQ or other AMQP 0-9-1 queue and starts a run for each message, acknowledging it once the run is queued.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "RabbitMQ", Types: []string{"amqp"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "queue", Label: "Queue", Type: "string", Required: true, Description: "The queue must exist: the trigger does not declare it."},
			{Name: "prefetch", Label: "Prefetch", Type: "number", Default: defaultPrefetch, Description: "How many unacknowledged messages the broker sends ahead, 1 to 1,000.", Advanced: true},
			{Name: "parseJSON", Label: "Parse JSON", Type: "boolean", Default: true, Description: "Read messages that hold JSON as JSON, rather than as text."},
		}}
}

func (rabbitmqTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }

func (rabbitmqTrigger) Check(n *Node, problem func(string, ...any)) {
	if credentialRef(n, "credential") == "" {
		problem("choose the broker")
	}
	switch q := paramString(n, "queue"); {
	case strings.TrimSpace(q) == "":
		problem("name the queue")
	case len(q) > maxAMQPName:
		problem("a queue name is at most %d bytes", maxAMQPName)
	}
	if v, ok := num(n.Parameters["prefetch"]); ok && (v < 1 || v > maxPrefetch || v != float64(int(v))) {
		problem("prefetch is a whole number from 1 to %d", maxPrefetch)
	}
}

func (rabbitmqTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return listenerTrigger(c), nil
}

func (rabbitmqTrigger) listen(ctx context.Context, l *listenCall) error {
	p, err := l.Params()
	if err != nil {
		return err
	}
	queue := strings.TrimSpace(str(p["queue"]))
	if queue == "" || len(queue) > maxAMQPName {
		return errors.New("name the queue")
	}
	prefetch := min(max(intParam(p, "prefetch", defaultPrefetch), 1), maxPrefetch)
	s, res, err := l.amqpSession(ctx, 30*time.Second)
	if err != nil {
		return err
	}
	defer s.Close()
	deliveries, err := s.Consume(ctx, queue, prefetch)
	if err != nil {
		return res.scrub(fmt.Errorf("could not consume %s: %w", queue, err))
	}
	l.connected()
	parse := p["parseJSON"] != false
	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-deliveries:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return res.scrub(amqpReason(s.Closed(), errors.New("the broker closed the channel")))
			}
			if err := l.emit(ctx, amqpItem(queue, d, parse)); err != nil {
				// Back to the queue, for the next connection or consumer.
				_ = d.Nack(false, true)
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			if err := d.Ack(false); err != nil {
				return res.scrub(fmt.Errorf("could not acknowledge a message: %w", err))
			}
		}
	}
}

// amqpItem is a delivery as the trigger's item.
func amqpItem(queue string, d amqp.Delivery, parse bool) map[string]any {
	it := map[string]any{"queue": queue, "exchange": d.Exchange, "routingKey": d.RoutingKey, "payload": decodePayload(d.Body, parse),
		"headers": amqpValue(d.Headers), "contentType": d.ContentType, "messageId": d.MessageId, "correlationId": d.CorrelationId,
		"replyTo": d.ReplyTo, "redelivered": d.Redelivered}
	if !d.Timestamp.IsZero() {
		it["timestamp"] = d.Timestamp.UTC().Format(time.RFC3339)
	}
	return it
}

// amqpValue turns an AMQP table value into a JSON one.
func amqpValue(v any) any {
	switch x := v.(type) {
	case nil, string, bool, int8, int16, int32, int64, int, uint8, uint16, uint32, uint64, float32, float64:
		return x
	case []byte:
		return decodePayload(x, false)
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	case amqp.Table:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[k] = amqpValue(e)
		}
		return m
	case []any:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = amqpValue(e)
		}
		return l
	default:
		return fmt.Sprint(x)
	}
}
