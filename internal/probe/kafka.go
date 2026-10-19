//go:build !probe_lean

package probe

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

func init() {
	Register("kafka-producer", checkKafka)
	RegisterValidator("kafka-producer", func(s *Spec) error {
		k := s.Kafka
		if k == nil || len(kafkaBrokers(k)) == 0 {
			return errors.New("at least one broker is required")
		}
		if err := need("topic", k.Topic); err != nil {
			return err
		}
		if err := oneOf("SASL mechanism", strings.ToLower(k.SASLMechanism), "none", "plain", "scram-sha-256", "scram-sha-512"); err != nil {
			return err
		}
		if m := strings.ToLower(k.SASLMechanism); m != "" && m != "none" {
			return need("SASL username", k.SASLUsername)
		}
		return nil
	})
}

func kafkaBrokers(k *Kafka) []string {
	var out []string
	for _, b := range k.Brokers {
		for _, p := range strings.Split(b, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func checkKafka(ctx context.Context, s *Spec, env *Env) Result {
	k := s.Kafka
	if k == nil {
		return fail("no Kafka settings")
	}
	var (
		certMu sync.Mutex
		cert   *Cert
	)
	dial := func(ctx context.Context, _, host string) (net.Conn, error) {
		conn, err := env.dial(ctx, s.network("tcp"), host)
		if err != nil || !k.SSL {
			return conn, err
		}
		name, _, _ := net.SplitHostPort(host)
		cfg, err := s.tlsConfig(env, name)
		if err != nil {
			conn.Close()
			return nil, err
		}
		tc := tls.Client(conn, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		cs := tc.ConnectionState()
		certMu.Lock()
		if cert == nil {
			cert = certOf(&cs, cfg, name)
		}
		certMu.Unlock()
		return tc, nil
	}
	opts := []kgo.Opt{
		kgo.SeedBrokers(kafkaBrokers(k)...),
		kgo.Dialer(dial),
		kgo.ClientID("wemanageit-uptime"),
		kgo.ProducerLinger(0),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.UnknownTopicRetries(2),
		kgo.MetadataMinAge(100 * time.Millisecond),
	}
	if d, has := ctx.Deadline(); has {
		opts = append(opts, kgo.RecordDeliveryTimeout(time.Until(d)))
	}
	if k.AllowAutoCreate {
		opts = append(opts, kgo.AllowAutoTopicCreation())
	}
	switch strings.ToLower(k.SASLMechanism) {
	case "plain":
		opts = append(opts, kgo.SASL(plain.Auth{User: k.SASLUsername, Pass: k.SASLPassword}.AsMechanism()))
	case "scram-sha-256":
		opts = append(opts, kgo.SASL(scram.Auth{User: k.SASLUsername, Pass: k.SASLPassword}.AsSha256Mechanism()))
	case "scram-sha-512":
		opts = append(opts, kgo.SASL(scram.Auth{User: k.SASLUsername, Pass: k.SASLPassword}.AsSha512Mechanism()))
	}
	cl, err := kgo.NewClient(opts...)
	if err != nil {
		return fail("Kafka client: %s", redactSecrets(err.Error(), k.SASLPassword))
	}
	defer cl.Close()
	if err := cl.Ping(ctx); err != nil {
		certMu.Lock()
		c := cert
		certMu.Unlock()
		return Result{Message: "connecting: " + redactSecrets(kafkaErr(err), k.SASLPassword), Cert: c}
	}
	msg := k.Message
	if msg == "" {
		b, _ := json.Marshal(map[string]any{"status": "up", "source": "wemanageit", "time": env.now().UTC().Format(time.RFC3339)})
		msg = string(b)
	}
	rec := &kgo.Record{Topic: k.Topic, Value: []byte(msg)}
	res := cl.ProduceSync(ctx, rec)
	certMu.Lock()
	c := cert
	certMu.Unlock()
	if err := res.FirstErr(); err != nil {
		r := fail("producing to %s: %s", k.Topic, redactSecrets(kafkaErr(err), k.SASLPassword))
		r.Cert = c
		return r
	}
	r := ok("message produced to %s (partition %d, offset %d)", k.Topic, rec.Partition, rec.Offset)
	r.Cert = c
	return r
}

func kafkaErr(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "no acknowledgement before the timeout"
	}
	return fmt.Sprint(err)
}
