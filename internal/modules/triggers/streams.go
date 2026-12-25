package triggers

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/nats-io/nats.go"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"

	"wemanageit/internal/netguard"
)

// decode is a message body as the run sees it: JSON values parsed, other
// text as a string, and binary data as {"base64": "…"}.
func decode(b []byte) any {
	var v any
	if json.Valid(b) && json.Unmarshal(b, &v) == nil {
		return v
	}
	if utf8.Valid(b) {
		return string(b)
	}
	return map[string]any{"base64": base64.StdEncoding.EncodeToString(b)}
}

// websocketListener runs each message from a WebSocket server, after
// sending the configured initial messages. A secret is sent as the
// Authorization header.
func websocketListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	if err := netguard.Refused(); err != nil {
		return err
	}
	opts := &websocket.DialOptions{HTTPHeader: http.Header{}}
	if secret != "" {
		opts.HTTPHeader.Set("Authorization", strings.TrimSpace(secret))
	}
	dial, cancel := context.WithTimeout(ctx, 30*time.Second)
	c, _, err := websocket.Dial(dial, str(t.Config, "url"), opts)
	cancel()
	if err != nil {
		return fmt.Errorf("could not connect: %w", err)
	}
	defer c.CloseNow()
	c.SetReadLimit(maxEmail)
	for _, msg := range list(t.Config, "initialMessages") {
		if err = c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			return err
		}
	}
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("connection ended: %w", err)
		}
		if err = m.emit(ctx, t, map[string]any{"url": str(t.Config, "url"), "message": decode(data)}); err != nil {
			m.status(ctx, t.ID, "error", "Could not start a run: "+err.Error())
		}
	}
}

// mqttListener subscribes to topics with a persistent session, and
// acknowledges each message once its run is queued.
func mqttListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	if err := netguard.Refused(); err != nil {
		return err
	}
	opts := mqtt.NewClientOptions().AddBroker(str(t.Config, "broker")).SetClientID("wmi-" + t.ID[:8] + "-" + t.ID[len(t.ID)-12:]).
		SetCleanSession(false).SetAutoReconnect(false).SetOrderMatters(true).SetAutoAckDisabled(true).SetConnectTimeout(30 * time.Second)
	if secret != "" {
		u, p := credentials(secret)
		opts.SetUsername(u).SetPassword(p)
	}
	failed := make(chan error, 1)
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		select {
		case failed <- fmt.Errorf("connection lost: %w", err):
		default:
		}
	})
	c := mqtt.NewClient(opts)
	if tok := c.Connect(); !tok.WaitTimeout(30*time.Second) || tok.Error() != nil {
		if tok.Error() != nil {
			return fmt.Errorf("could not connect: %w", tok.Error())
		}
		return errors.New("could not connect: timed out")
	}
	defer c.Disconnect(250)
	qos := byte(num(t.Config, "qos", 1))
	topics := map[string]byte{}
	for _, topic := range list(t.Config, "topics") {
		topics[topic] = qos
	}
	tok := c.SubscribeMultiple(topics, func(_ mqtt.Client, msg mqtt.Message) {
		err := m.emit(ctx, t, map[string]any{"topic": msg.Topic(), "payload": decode(msg.Payload()), "retained": msg.Retained(), "qos": msg.Qos()})
		if err != nil {
			// Unacknowledged, the broker sends it again on reconnection.
			select {
			case failed <- fmt.Errorf("could not start a run: %w", err):
			default:
			}
			return
		}
		msg.Ack()
	})
	if !tok.WaitTimeout(30*time.Second) || tok.Error() != nil {
		return fmt.Errorf("could not subscribe: %v", tok.Error())
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		return err
	}
}

// kafkaListener consumes topics in a consumer group, committing each
// record once its run is queued. New groups start at the newest records
// unless fromBeginning is set.
func kafkaListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	reset := kgo.NewOffset().AtEnd()
	if b, _ := t.Config["fromBeginning"].(bool); b {
		reset = kgo.NewOffset().AtStart()
	}
	opts := []kgo.Opt{kgo.SeedBrokers(list(t.Config, "brokers")...), kgo.ConsumerGroup(str(t.Config, "group")), kgo.ConsumeTopics(list(t.Config, "topics")...),
		kgo.DisableAutoCommit(), kgo.ConsumeResetOffset(reset), kgo.FetchMaxWait(5 * time.Second)}
	if b, _ := t.Config["tls"].(bool); b {
		opts = append(opts, kgo.DialTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}))
	}
	if secret != "" {
		u, p := credentials(secret)
		opts = append(opts, kgo.SASL(plain.Auth{User: u, Pass: p}.AsMechanism()))
	}
	c, err := kgo.NewClient(opts...)
	if err != nil {
		return err
	}
	defer c.Close()
	for {
		fetches := c.PollFetches(ctx)
		if ctx.Err() != nil || fetches.IsClientClosed() {
			return nil
		}
		if errs := fetches.Errors(); len(errs) > 0 {
			return fmt.Errorf("%s: %w", errs[0].Topic, errs[0].Err)
		}
		var failure error
		fetches.EachRecord(func(r *kgo.Record) {
			if failure != nil {
				return
			}
			headers := map[string]string{}
			for _, h := range r.Headers {
				headers[h.Key] = string(h.Value)
			}
			event := map[string]any{"topic": r.Topic, "partition": r.Partition, "offset": r.Offset, "key": string(r.Key),
				"value": decode(r.Value), "headers": headers, "timestamp": r.Timestamp.UTC().Format(time.RFC3339Nano)}
			if failure = m.emit(ctx, t, event); failure == nil {
				failure = c.CommitRecords(ctx, r)
			}
		})
		if failure != nil {
			// The uncommitted records are delivered again.
			return fmt.Errorf("could not start a run: %w", failure)
		}
	}
}

// natsListener subscribes to a subject, in a queue group when set so
// several Cores share the messages.
func natsListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	failed := make(chan error, 1)
	if err := netguard.Refused(); err != nil {
		return err
	}
	opts := []nats.Option{nats.Name("WeManageIt trigger " + t.Name), nats.NoReconnect(), nats.Timeout(30 * time.Second),
		nats.ClosedHandler(func(*nats.Conn) {
			select {
			case failed <- errors.New("connection closed"):
			default:
			}
		})}
	if secret != "" {
		// user:password (or two lines), otherwise a token.
		if strings.ContainsAny(strings.TrimSpace(secret), ":\n") {
			opts = append(opts, nats.UserInfo(credentials(secret)))
		} else {
			opts = append(opts, nats.Token(strings.TrimSpace(secret)))
		}
	}
	nc, err := nats.Connect(str(t.Config, "url"), opts...)
	if err != nil {
		return fmt.Errorf("could not connect: %w", err)
	}
	defer nc.Close()
	handle := func(msg *nats.Msg) {
		headers := map[string]string{}
		for k := range msg.Header {
			headers[k] = msg.Header.Get(k)
		}
		if err := m.emit(ctx, t, map[string]any{"subject": msg.Subject, "data": decode(msg.Data), "headers": headers, "reply": msg.Reply}); err != nil {
			m.status(ctx, t.ID, "error", "Could not start a run: "+err.Error())
		}
	}
	if q := str(t.Config, "queue"); q != "" {
		_, err = nc.QueueSubscribe(str(t.Config, "subject"), q, handle)
	} else {
		_, err = nc.Subscribe(str(t.Config, "subject"), handle)
	}
	if err != nil {
		return fmt.Errorf("could not subscribe: %w", err)
	}
	if err = nc.Flush(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		return err
	}
}

// amqpListener consumes a queue (RabbitMQ and other AMQP 0-9-1 brokers),
// acknowledging each message once its run is queued. A secret holds
// user:password for the URL.
func amqpListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	if err := netguard.Refused(); err != nil {
		return err
	}
	address := str(t.Config, "url")
	if secret != "" {
		u, err := url.Parse(address)
		if err != nil {
			return errors.New("the AMQP URL is not valid")
		}
		user, password := credentials(secret)
		u.User = url.UserPassword(user, password)
		address = u.String()
	}
	conn, err := amqp.DialConfig(address, amqp.Config{Dial: amqp.DefaultDial(30 * time.Second), Properties: amqp.Table{"connection_name": "WeManageIt trigger " + t.Name}})
	if err != nil {
		return fmt.Errorf("could not connect: %w", err)
	}
	defer conn.Close()
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	if err = ch.Qos(10, 0, false); err != nil {
		return err
	}
	deliveries, err := ch.ConsumeWithContext(ctx, str(t.Config, "queue"), "wmi-"+t.ID, false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("could not consume %s: %w", str(t.Config, "queue"), err)
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-deliveries:
			if !ok {
				return errors.New("the broker closed the channel")
			}
			headers := map[string]any{}
			for k, v := range d.Headers {
				headers[k] = fmt.Sprint(v)
			}
			event := map[string]any{"queue": str(t.Config, "queue"), "exchange": d.Exchange, "routingKey": d.RoutingKey, "body": decode(d.Body),
				"headers": headers, "contentType": d.ContentType, "messageId": d.MessageId, "redelivered": d.Redelivered}
			if err := m.emit(ctx, t, event); err != nil {
				_ = d.Nack(false, true)
				return fmt.Errorf("could not start a run: %w", err)
			}
			if err := d.Ack(false); err != nil {
				return err
			}
		}
	}
}

func init() {
	listeners["websocket"] = websocketListener
	listeners["mqtt"] = mqttListener
	listeners["kafka"] = kafkaListener
	listeners["nats"] = natsListener
	listeners["amqp"] = amqpListener
}
