package flows

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

// The Kafka node sends items as records to a topic; the Kafka Trigger
// consumes topics in a consumer group and starts a run for each record,
// committing its offset once the run is queued. Both use franz-go with a
// kafka Connection Resource.

func init() {
	registerNode(kafkaNode{})
	registerNode(kafkaTrigger{})
	protocolTypes["core.kafka"] = true
}

const (
	defaultKafkaTimeout = 30
	maxKafkaTimeout     = 300
	// maxKafkaRecord bounds a record the trigger fetches.
	maxKafkaRecord = 4 << 20
)

// kafkaName is a topic or consumer group name Kafka accepts.
var kafkaName = regexp.MustCompile(`^[A-Za-z0-9._\-]{1,249}$`)

var kafkaSASL = []string{"none", "plain", "scram-sha-256", "scram-sha-512"}

// kafkaClient makes a client for the node's kafka resource.
func (c *NodeCall) kafkaClient(ctx context.Context, timeout time.Duration, extra ...kgo.Opt) (*kgo.Client, *protoRes, error) {
	p, err := c.openProto(ctx, "kafka")
	if err != nil {
		return nil, nil, err
	}
	brokers := splitList(p.text("brokers"))
	if len(brokers) == 0 {
		return nil, p, fmt.Errorf("resource %s names no brokers", p.Name)
	}
	for i, b := range brokers {
		if _, _, err := net.SplitHostPort(b); err != nil {
			brokers[i] = hostPort(strings.Trim(b, "[]"), 9092)
		}
	}
	opts := []kgo.Opt{kgo.SeedBrokers(brokers...), kgo.ClientID("wemanageit-flows"), kgo.DialTimeout(min(timeout, 30*time.Second)),
		kgo.Dialer(p.dialHosts(ctx, brokers, min(timeout, 30*time.Second), p.flag("tls")))}
	user, pass := p.text("user"), p.text("password")
	switch mech := cmpOr(strings.ToLower(p.text("sasl")), "none"); mech {
	case "none":
	case "plain":
		opts = append(opts, kgo.SASL(plain.Auth{User: user, Pass: pass}.AsMechanism()))
	case "scram-sha-256":
		opts = append(opts, kgo.SASL(scram.Auth{User: user, Pass: pass}.AsSha256Mechanism()))
	case "scram-sha-512":
		opts = append(opts, kgo.SASL(scram.Auth{User: user, Pass: pass}.AsSha512Mechanism()))
	default:
		return nil, p, fmt.Errorf("resource %s: SASL is one of %s, not %q", p.Name, strings.Join(kafkaSASL, ", "), mech)
	}
	cl, err := kgo.NewClient(append(opts, extra...)...)
	if err != nil {
		return nil, p, p.scrub(fmt.Errorf("resource %s: %w", p.Name, err))
	}
	return cl, p, nil
}

// --- Kafka -------------------------------------------------------------------

type kafkaNode struct{}

func (kafkaNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.kafka", Version: 1, Title: "Kafka", Group: "core", Mode: "once", Icon: "message-square", Docs: "flow-nodes/kafka.md",
		Description: "Sends each item as a record to a Kafka topic, with a key and headers.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Kafka", Types: []string{"kafka"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "topic", Label: "Topic", Type: "string", Required: true},
			{Name: "message", Label: "Message", Type: "string", Description: "Text is sent as it is, and other values as JSON. Empty sends the item as JSON."},
			{Name: "key", Label: "Key", Type: "string", Description: "Records with the same key go to the same partition, in order."},
			keyValueSpec("headers", "Headers", nil),
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultKafkaTimeout, Description: "For the whole node run, up to 300.", Advanced: true},
		}}
}

func (kafkaNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (kafkaNode) Check(n *Node, problem func(string, ...any)) {
	if credentialRef(n, "credential") == "" {
		problem("choose the Kafka cluster")
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxKafkaTimeout) {
		problem("a timeout is 1 to %d seconds", maxKafkaTimeout)
	}
	switch topic := paramString(n, "topic"); {
	case strings.TrimSpace(topic) == "":
		problem("name the topic")
	case !strings.Contains(topic, "{{") && !kafkaName.MatchString(topic):
		problem("a topic is letters, digits, ., _ and -, up to 249 characters")
	}
}

func (kafkaNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	timeout := timeoutParam(c.Node, defaultKafkaTimeout, maxKafkaTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	records := make([]*kgo.Record, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		topic := strings.TrimSpace(str(p["topic"]))
		if !kafkaName.MatchString(topic) {
			return nil, itemError(len(in), i, fmt.Errorf("%q is not a topic name", topic))
		}
		msg := p["message"]
		if s, ok := msg.(string); msg == nil || ok && s == "" {
			msg = it.JSON
		}
		value, err := encodePayload(msg)
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		r := &kgo.Record{Topic: topic, Value: value}
		if k := str(p["key"]); k != "" {
			r.Key = []byte(k)
		}
		for _, h := range listRows(p["headers"]) {
			if name := strings.TrimSpace(str(h["name"])); name != "" {
				r.Headers = append(r.Headers, kgo.RecordHeader{Key: name, Value: []byte(str(h["value"]))})
			}
		}
		records = append(records, r)
	}
	cl, res, err := c.kafkaClient(ctx, timeout, kgo.RequiredAcks(kgo.AllISRAcks()), kgo.ProducerBatchMaxBytes(maxItemBytes+64<<10))
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	results := cl.ProduceSync(ctx, records...)
	out := make([]Item, 0, len(results))
	sent := 0
	var first error
	for i, r := range results {
		if r.Err != nil {
			if first == nil {
				first = itemError(len(in), i, r.Err)
			}
			continue
		}
		sent++
		out = append(out, Item{JSON: map[string]any{"topic": r.Record.Topic, "partition": r.Record.Partition, "offset": r.Record.Offset},
			PairedItem: []Pair{{Item: i}}})
	}
	first = res.scrub(first)
	c.r.changed(ctx, c, "kafka.produce", res.ID, first, map[string]any{"resource": res.Name, "records": sent, "failed": len(records) - sent})
	if first != nil {
		return nil, fmt.Errorf("%s: %d of %d records sent: %w", res.Name, sent, len(records), first)
	}
	c.Logf("%d record(s) sent to %s", sent, res.Name)
	return one(out), nil
}

// --- Kafka Trigger -----------------------------------------------------------

type kafkaTrigger struct{}

func (kafkaTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.kafka", Version: 1, Title: "Kafka Trigger", Group: "trigger", Trigger: true, Mode: "once", Icon: "message-square", Docs: "flow-nodes/kafka-trigger.md",
		Description: "Consumes Kafka topics in a consumer group and starts a run for each record, committing it once the run is queued.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Kafka", Types: []string{"kafka"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "topics", Label: "Topics", Type: "fieldList", Required: true},
			{Name: "group", Label: "Consumer group", Type: "string", Required: true,
				Description: "Kafka keeps the group's committed offsets. Other consumers in the same group share the topics' partitions."},
			{Name: "startFrom", Label: "Start from", Type: "options", Options: []string{"latest", "earliest"}, Default: "latest",
				Description: "Where a group with no committed offset starts.", Choices: []Choice{
					{Value: "latest", Label: "New records only"}, {Value: "earliest", Label: "The oldest record kept"}}},
			{Name: "parseJSON", Label: "Parse JSON", Type: "boolean", Default: true, Description: "Read records that hold JSON as JSON, rather than as text."},
		}}
}

func (kafkaTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }

func (kafkaTrigger) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "startFrom", []string{"latest", "earliest"}, problem)
	if credentialRef(n, "credential") == "" {
		problem("choose the Kafka cluster")
	}
	topics := splitList(n.Parameters["topics"])
	if len(topics) == 0 {
		problem("name a topic")
	}
	for _, t := range topics {
		if !strings.Contains(t, "{{") && !kafkaName.MatchString(t) {
			problem("topic %q: use letters, digits, ., _ and -, up to 249 characters", t)
		}
	}
	switch g := paramString(n, "group"); {
	case strings.TrimSpace(g) == "":
		problem("name the consumer group")
	case !strings.Contains(g, "{{") && !kafkaName.MatchString(g):
		problem("a consumer group is letters, digits, ., _ and -, up to 249 characters")
	}
}

func (kafkaTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return listenerTrigger(c), nil
}

func (kafkaTrigger) listen(ctx context.Context, l *listenCall) error {
	p, err := l.Params()
	if err != nil {
		return err
	}
	topics := splitList(p["topics"])
	group := strings.TrimSpace(str(p["group"]))
	if len(topics) == 0 || !kafkaName.MatchString(group) {
		return errors.New("name the topics and the consumer group")
	}
	for _, t := range topics {
		if !kafkaName.MatchString(t) {
			return fmt.Errorf("%q is not a topic name", t)
		}
	}
	start := kgo.NewOffset().AtEnd()
	if str(p["startFrom"]) == "earliest" {
		start = kgo.NewOffset().AtStart()
	}
	cl, res, err := l.kafkaClient(ctx, 30*time.Second, kgo.ConsumerGroup(group), kgo.ConsumeTopics(topics...), kgo.DisableAutoCommit(),
		kgo.ConsumeResetOffset(start), kgo.FetchMaxPartitionBytes(maxKafkaRecord), kgo.FetchMaxBytes(4*maxKafkaRecord))
	if err != nil {
		return err
	}
	defer cl.Close()
	// Joining the group needs the brokers: wait for them before saying
	// the listener is up.
	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = cl.Ping(pctx)
	cancel()
	if err != nil {
		return res.scrub(fmt.Errorf("could not reach %s: %w", res.Name, err))
	}
	l.connected()
	parse := p["parseJSON"] != false
	for {
		fetches := cl.PollRecords(ctx, 100)
		if ctx.Err() != nil {
			return nil
		}
		if fetches.IsClientClosed() {
			return errors.New("the client closed")
		}
		var ferr error
		fetches.EachError(func(topic string, part int32, err error) {
			if ferr == nil {
				ferr = fmt.Errorf("%s/%d: %w", topic, part, err)
			}
		})
		if ferr != nil {
			return res.scrub(ferr)
		}
		for _, r := range fetches.Records() {
			if err := l.emit(ctx, kafkaItem(r, parse)); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			// The run is queued: commit the record, so the group moves on,
			// even when the listener is stopping, so it is not run twice.
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			err := cl.CommitRecords(cctx, r)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return res.scrub(fmt.Errorf("could not commit %s/%d at %d: %w", r.Topic, r.Partition, r.Offset, err))
			}
		}
	}
}

// kafkaItem is a record as the trigger's item.
func kafkaItem(r *kgo.Record, parse bool) map[string]any {
	headers := map[string]any{}
	for _, h := range r.Headers {
		headers[h.Key] = decodePayload(h.Value, false)
	}
	var key any
	if r.Key != nil {
		key = decodePayload(r.Key, false)
	}
	return map[string]any{"topic": r.Topic, "partition": r.Partition, "offset": r.Offset, "key": key, "headers": headers,
		"timestamp": r.Timestamp.UTC().Format(time.RFC3339Nano), "payload": decodePayload(r.Value, parse)}
}
