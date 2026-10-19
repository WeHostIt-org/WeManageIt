//go:build !probe_lean

package probe

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func init() {
	Register("mqtt", checkMQTT)
	RegisterValidator("mqtt", func(s *Spec) error {
		if s.MQTT == nil {
			return errors.New("topic is required")
		}
		if err := need("topic", s.MQTT.Topic); err != nil {
			return err
		}
		if err := oneOf("check type", s.MQTT.CheckType, "keyword", "json-query"); err != nil {
			return err
		}
		if s.MQTT.CheckType == "json-query" {
			if err := need("JSON query", s.JSONQuery); err != nil {
				return err
			}
		}
		_, err := mqttBroker(s)
		return err
	})
}

// mqttBroker is the broker URL from URL or Hostname (with or without a
// scheme) and Port, normalised to paho's schemes.
func mqttBroker(s *Spec) (*url.URL, error) {
	raw := strings.TrimSpace(s.URL)
	if raw == "" {
		raw = strings.TrimSpace(s.Hostname)
	}
	if raw == "" {
		return nil, errors.New("broker URL or hostname is required")
	}
	if !strings.Contains(raw, "://") {
		raw = "mqtt://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("broker %q is not a host or URL", raw)
	}
	switch u.Scheme {
	case "mqtt", "tcp":
		u.Scheme = "tcp"
	case "mqtts", "ssl", "tls":
		u.Scheme = "ssl"
	case "ws", "wss":
	default:
		return nil, fmt.Errorf("broker scheme %q is not mqtt, mqtts, ws or wss", u.Scheme)
	}
	if u.Port() == "" {
		port := s.Port
		if port == 0 {
			port = map[string]int{"tcp": 1883, "ssl": 8883, "ws": 80, "wss": 443}[u.Scheme]
		}
		u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
	}
	if (u.Scheme == "ws" || u.Scheme == "wss") && s.MQTT != nil && s.MQTT.WebsocketPath != "" {
		u.Path = "/" + strings.TrimPrefix(s.MQTT.WebsocketPath, "/")
	}
	u.User = nil
	return u, nil
}

func checkMQTT(ctx context.Context, s *Spec, env *Env) Result {
	m := s.MQTT
	if m == nil {
		return fail("no MQTT settings")
	}
	broker, err := mqttBroker(s)
	if err != nil {
		return fail("%v", err)
	}
	tlsCfg, err := s.tlsConfig(env, broker.Hostname())
	if err != nil {
		return fail("%v", err)
	}
	id := make([]byte, 6)
	rand.Read(id)
	opts := mqtt.NewClientOptions().
		AddBroker(broker.String()).
		SetClientID("wemanageit-" + hex.EncodeToString(id)).
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectRetry(false).
		SetTLSConfig(tlsCfg).
		SetOrderMatters(false)
	if m.Username != "" {
		opts.SetUsername(m.Username)
		opts.SetPassword(m.Password)
	}
	wait := 30 * time.Second
	if d, has := ctx.Deadline(); has {
		wait = time.Until(d)
	}
	opts.SetConnectTimeout(wait)
	// cert is set by paho's dial goroutine, which may still be running
	// when a connect times out.
	var (
		certMu   sync.Mutex
		seenCert *Cert
	)
	setCert := func(c *Cert) {
		certMu.Lock()
		seenCert = c
		certMu.Unlock()
	}
	certNow := func() *Cert {
		certMu.Lock()
		defer certMu.Unlock()
		return seenCert
	}
	if broker.Scheme == "tcp" || broker.Scheme == "ssl" {
		opts.SetCustomOpenConnectionFn(func(u *url.URL, _ mqtt.ClientOptions) (net.Conn, error) {
			conn, err := env.dial(ctx, s.network("tcp"), u.Host)
			if err != nil || u.Scheme != "ssl" {
				return conn, err
			}
			tc := tls.Client(conn, tlsCfg)
			if err := tc.HandshakeContext(ctx); err != nil {
				conn.Close()
				return nil, err
			}
			cs := tc.ConnectionState()
			setCert(certOf(&cs, tlsCfg, u.Hostname()))
			return tc, nil
		})
	}
	msgs := make(chan mqtt.Message, 1)
	c := mqtt.NewClient(opts)
	t := c.Connect()
	// Disconnect also ends a connection still being set up when the wait
	// below times out.
	defer c.Disconnect(0)
	if !t.WaitTimeout(wait) {
		return Result{Message: "no answer from the broker", Cert: certNow()}
	}
	if err := t.Error(); err != nil {
		return Result{Message: "connecting: " + redactSecrets(err.Error(), m.Password), Cert: certNow()}
	}
	cert := certNow()
	st := c.Subscribe(m.Topic, 0, func(_ mqtt.Client, msg mqtt.Message) {
		select {
		case msgs <- msg:
		default:
		}
	})
	if !st.WaitTimeout(time.Until(deadlineOr(ctx, wait))) {
		return Result{Message: "subscribing to " + m.Topic + ": no answer", Cert: cert}
	}
	if err := st.Error(); err != nil {
		return Result{Message: "subscribing to " + m.Topic + ": " + err.Error(), Cert: cert}
	}
	var msg mqtt.Message
	select {
	case msg = <-msgs:
	case <-ctx.Done():
		return Result{Message: "no message on " + m.Topic, Cert: cert}
	}
	r := mqttMatch(ctx, s, msg.Topic(), string(msg.Payload()))
	r.Cert = cert
	return r
}

func deadlineOr(ctx context.Context, d time.Duration) time.Time {
	if dl, has := ctx.Deadline(); has {
		return dl
	}
	return time.Now().Add(d)
}

// mqttMatch checks a received message against the keyword or JSON query.
func mqttMatch(ctx context.Context, s *Spec, topic, payload string) Result {
	m := s.MQTT
	shown := payload
	if len(shown) > 200 {
		shown = shown[:200] + "…"
	}
	if m.CheckType == "json-query" {
		r := jsonQueryResult(ctx, s.JSONQuery, s.JSONOperator, s.ExpectedValue, []byte(payload))
		r.NoRetry = !r.Up && s.RetryOnlyOnStatusCodeFailure
		return r
	}
	if !strings.Contains(payload, m.SuccessMessage) {
		return Result{Message: fmt.Sprintf("message mismatch on %s: %s", topic, shown), NoRetry: s.RetryOnlyOnStatusCodeFailure}
	}
	return ok("topic %s: %s", topic, shown)
}
