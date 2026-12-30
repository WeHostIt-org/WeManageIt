package subscribe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/nats-io/nats.go"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	"wemanageit/internal/netguard"
)

// listenMQTT keeps a session with the broker, which holds messages with a
// quality of service of 1 while Core is away.
func listenMQTT(ctx context.Context, b Broker, o Options, handle func(context.Context, []Message) error) error {
	if err := netguard.Refused(); err != nil {
		return err
	}
	id, clean := o.Name, o.Name == ""
	if clean {
		r := make([]byte, 8)
		_, _ = rand.Read(r)
		id = "wmi-" + hex.EncodeToString(r)
	}
	failed, in := make(chan error, 1), make(chan pending, maxBatch)
	// Ends the callbacks before the client waits for them.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	opts := mqttOptions(ctx, b, id, clean)
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) { fail(failed, fmt.Errorf("connection lost: %w", err)) })
	take := func(_ mqtt.Client, msg mqtt.Message) {
		labels, ok := Labels(o.Topics, msg.Topic())
		if !ok {
			// The session still has a topic from before a change.
			msg.Ack()
			return
		}
		m := Message{Topic: msg.Topic(), Body: msg.Payload(), Labels: labels, At: time.Now()}
		select {
		case in <- pending{m, msg.Ack}:
		case <-ctx.Done():
		}
	}
	// Messages the broker held for the session can come before this
	// connection has subscribed.
	opts.SetDefaultPublishHandler(take)
	c := mqtt.NewClient(opts)
	if err := await(ctx, c.Connect()); err != nil {
		c.Disconnect(0)
		return fmt.Errorf("could not connect: %w", err)
	}
	defer c.Disconnect(100)
	defer cancel()
	filters := map[string]byte{}
	for _, t := range o.Topics {
		filters[t.Filter] = 1
	}
	tok := c.SubscribeMultiple(filters, take)
	if err := await(ctx, tok); err != nil {
		return fmt.Errorf("could not subscribe: %w", err)
	}
	if s, ok := tok.(*mqtt.SubscribeToken); ok {
		for filter, code := range s.Result() {
			if code >= 0x80 {
				return fmt.Errorf("the broker refused the subscription to %s", filter)
			}
		}
	}
	o.Ready()
	return batches(ctx, in, failed, handle)
}

// Forget has an MQTT broker end the session of a listener that is gone, so
// that it stops holding messages for it. Other brokers hold nothing.
func Forget(ctx context.Context, b Broker, name string) error {
	if b.Kind != "mqtt" || name == "" || len(b.Addresses) == 0 {
		return nil
	}
	if err := netguard.Refused(); err != nil {
		return err
	}
	c := mqtt.NewClient(mqttOptions(ctx, b, name, true))
	err := await(ctx, c.Connect())
	c.Disconnect(100)
	return b.scrub(err)
}

func mqttOptions(ctx context.Context, b Broker, id string, clean bool) *mqtt.ClientOptions {
	opts := mqtt.NewClientOptions().AddBroker("tcp://" + b.Addresses[0]).SetClientID(id).SetCleanSession(clean).
		SetAutoReconnect(false).SetConnectRetry(false).SetOrderMatters(true).SetAutoAckDisabled(true).
		SetConnectTimeout(timeout).SetWriteTimeout(timeout).SetKeepAlive(30 * time.Second).
		SetCustomOpenConnectionFn(func(u *url.URL, _ mqtt.ClientOptions) (net.Conn, error) { return b.dial(ctx, "tcp", u.Host) })
	if b.User != "" {
		opts.SetUsername(b.User).SetPassword(b.Password)
	}
	return opts
}

func await(ctx context.Context, tok mqtt.Token) error {
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-tok.Done():
		return tok.Error()
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return errors.New("timed out")
	}
}

// listenKafka reads topics in a consumer group and commits what is stored.
func listenKafka(ctx context.Context, b Broker, o Options, handle func(context.Context, []Message) error) error {
	topics := []string{}
	for _, t := range o.Topics {
		topics = append(topics, t.Text)
	}
	opts := []kgo.Opt{kgo.SeedBrokers(b.Addresses...), kgo.ClientID("wemanageit-observe"), kgo.ConsumeTopics(topics...), kgo.Dialer(b.dial),
		kgo.FetchMaxWait(time.Second), kgo.FetchMaxBytes(16 << 20), kgo.BrokerMaxReadBytes(64 << 20)}
	group := o.Group
	if group == "" {
		group = o.Name
	}
	if o.Name != "" {
		start := kgo.NewOffset().AtEnd()
		if o.FromStart {
			start = kgo.NewOffset().AtStart()
		}
		opts = append(opts, kgo.ConsumerGroup(group), kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(), kgo.ConsumeResetOffset(start))
	} else {
		opts = append(opts, kgo.ConsumeResetOffset(kgo.NewOffset().AtEnd().Relative(-5)))
	}
	switch strings.ToLower(b.SASL) {
	case "", "none":
	case "plain":
		opts = append(opts, kgo.SASL(plain.Auth{User: b.User, Pass: b.Password}.AsMechanism()))
	case "scram-sha-256":
		opts = append(opts, kgo.SASL(scram.Auth{User: b.User, Pass: b.Password}.AsSha256Mechanism()))
	case "scram-sha-512":
		opts = append(opts, kgo.SASL(scram.Auth{User: b.User, Pass: b.Password}.AsSha512Mechanism()))
	default:
		return fmt.Errorf("SASL is none, plain, scram-sha-256 or scram-sha-512, not %q", b.SASL)
	}
	c, err := kgo.NewClient(opts...)
	if err != nil {
		return err
	}
	defer c.CloseAllowingRebalance()
	// The client connects when it first reads and then keeps trying: ask
	// once, so that a wrong address or password is known.
	pctx, cancel := context.WithTimeout(ctx, timeout)
	err = c.Ping(pctx)
	cancel()
	if err != nil {
		return fmt.Errorf("could not connect: %w", err)
	}
	o.Ready()
	for {
		f := c.PollRecords(ctx, maxBatch)
		if ctx.Err() != nil || f.IsClientClosed() {
			return nil
		}
		for _, e := range f.Errors() {
			return fmt.Errorf("%s: %w", e.Topic, e.Err)
		}
		msgs := []Message{}
		f.EachRecord(func(r *kgo.Record) {
			if len(r.Value) <= maxMessage {
				msgs = append(msgs, Message{Topic: r.Topic, Key: string(r.Key), Body: r.Value, Labels: map[string]string{"topic": r.Topic}, At: r.Timestamp})
			}
		})
		if len(msgs) > 0 {
			if err := handle(ctx, msgs); err != nil {
				return err
			}
		}
		if o.Name != "" && !f.Empty() {
			if err := c.CommitRecords(ctx, f.Records()...); err != nil {
				return fmt.Errorf("could not commit: %w", err)
			}
		}
		c.AllowRebalance()
	}
}

// natsDialer has NATS connect through the broker's checked dialer.
type natsDialer struct {
	ctx context.Context
	b   Broker
}

func (d natsDialer) Dial(network, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(d.ctx, timeout)
	defer cancel()
	return d.b.Dial(ctx, network, address)
}

// SkipTLSHandshake is false: NATS starts TLS after the server's greeting.
func (natsDialer) SkipTLSHandshake() bool { return false }

func listenNATS(ctx context.Context, b Broker, o Options, handle func(context.Context, []Message) error) error {
	if err := netguard.Refused(); err != nil {
		return err
	}
	failed, in := make(chan error, 1), make(chan pending, maxBatch)
	urls := []string{}
	for _, a := range b.Addresses {
		urls = append(urls, "nats://"+a)
	}
	opts := []nats.Option{nats.Name("WeManageIt Observe"), nats.NoReconnect(), nats.Timeout(timeout), nats.SetCustomDialer(natsDialer{ctx, b}),
		// Addresses that the server suggests were not checked by anyone.
		nats.IgnoreDiscoveredServers(),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err == nil {
				err = errors.New("the server closed it")
			}
			fail(failed, fmt.Errorf("connection lost: %w", err))
		}),
		nats.ErrorHandler(func(_ *nats.Conn, s *nats.Subscription, err error) {
			if errors.Is(err, nats.ErrSlowConsumer) && s != nil {
				if n, e := s.Dropped(); e == nil {
					o.Lost(n)
				}
				return
			}
			fail(failed, err)
		})}
	if b.TLS {
		host, _, _ := net.SplitHostPort(b.Addresses[0])
		cfg := b.tls(host)
		if len(b.Addresses) > 1 {
			cfg.ServerName = "" // each server's own name
		}
		opts = append(opts, nats.Secure(cfg))
	}
	switch {
	case b.Token != "":
		opts = append(opts, nats.Token(b.Token))
	case b.User != "":
		opts = append(opts, nats.UserInfo(b.User, b.Password))
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c, err := nats.Connect(strings.Join(urls, ","), opts...)
	if err != nil {
		return fmt.Errorf("could not connect: %w", err)
	}
	defer c.Close()
	defer cancel()
	for _, t := range o.Topics {
		s, err := c.Subscribe(t.Filter, func(msg *nats.Msg) {
			labels, _ := Labels(o.Topics, msg.Subject)
			select {
			case in <- pending{Message{Topic: msg.Subject, Body: msg.Data, Labels: labels, At: time.Now()}, nil}:
			case <-ctx.Done():
			}
		})
		if err != nil {
			return fmt.Errorf("could not subscribe to %s: %w", t.Text, err)
		}
		_ = s.SetPendingLimits(100000, 64<<20)
	}
	if err := c.FlushTimeout(timeout); err != nil {
		return fmt.Errorf("could not subscribe: %w", err)
	}
	o.Ready()
	return batches(ctx, in, failed, handle)
}
