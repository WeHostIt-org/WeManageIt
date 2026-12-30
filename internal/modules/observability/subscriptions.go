package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/subscribe"
)

// Subscriptions listen to a message broker (MQTT, Kafka or NATS) and keep
// its messages as metrics or log lines, through the mapping HTTP endpoints
// use. The broker is a saved Connection (Kafka and MQTT) or entered in the
// subscription, whose secrets are sealed. The active Core runs them; a
// message is acknowledged once it is stored
// (docs/OBSERVABILITY.md#subscriptions).

const subscriptionPurpose = "observability.subscription"

// SubscriptionBroker is where a subscription listens: a Connection, or an
// address and sign-in of its own.
type SubscriptionBroker struct {
	WorkspaceID    string `json:"workspaceId,omitempty"`
	ConnectionID   string `json:"connectionId,omitempty"`
	ConnectionName string `json:"connectionName,omitempty"`
	// Addresses are host:port entries separated by commas.
	Addresses string `json:"addresses,omitempty"`
	User      string `json:"user,omitempty"`
	TLS       bool   `json:"tls,omitempty"`
	// SASL is Kafka's sign-in: none, plain, scram-sha-256 or scram-sha-512.
	SASL         string `json:"sasl,omitempty"`
	AllowPrivate bool   `json:"allowPrivate,omitempty"`
}

// SubscriptionConfig says what is kept of the messages, and how they are
// read.
type SubscriptionConfig struct {
	Mapping ingest.Mapping `json:"mapping"`
	// Group is Kafka's consumer group; empty uses one of the
	// subscription's own.
	Group string `json:"group,omitempty"`
	// FromStart has a new Kafka group begin at the oldest message kept.
	FromStart bool `json:"fromStart,omitempty"`
	// MaxPerSecond slows reading to this many messages; 0 is no limit.
	MaxPerSecond int `json:"maxPerSecond,omitempty"`
}

// SubscriptionStatus is how a subscription is doing.
type SubscriptionStatus struct {
	// State is off, connecting, connected or retrying.
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// NextTry is when a lost connection is tried again.
	NextTry     *time.Time `json:"nextTry,omitempty"`
	LastMessage *time.Time `json:"lastMessage,omitempty"`
	PerMinute   int        `json:"perMinute"`
	// Messages, Accepted (samples or lines), Rejected and Dropped count
	// since it was last started.
	Messages int64              `json:"messages"`
	Accepted int64              `json:"accepted"`
	Rejected int64              `json:"rejected"`
	Dropped  int64              `json:"dropped"`
	Recent   []ingest.Rejection `json:"recent,omitempty"`
}

// Subscription is a subscription as the Ingestion page shows it.
type Subscription struct {
	ID     string             `json:"id"`
	Name   string             `json:"name"`
	Kind   string             `json:"kind"` // mqtt, kafka or nats
	Broker SubscriptionBroker `json:"broker"`
	// Auth says which secrets are set: password, token.
	Auth          map[string]bool        `json:"auth"`
	Topics        []string               `json:"topics"`
	Config        SubscriptionConfig     `json:"config"`
	Relabel       []ingest.RelabelConfig `json:"relabel"`
	EnvironmentID string                 `json:"environmentId"`
	Enabled       bool                   `json:"enabled"`
	Status        SubscriptionStatus     `json:"status"`
	CreatedBy     string                 `json:"createdBy"`
	Version       int                    `json:"version"`

	sealed map[string]string
	runAs  string
}

// SubscriptionInput creates or replaces a subscription; a secret left out
// keeps the stored one, and "" clears it.
type SubscriptionInput struct {
	Name          string                 `json:"name"`
	Kind          string                 `json:"kind"`
	Broker        SubscriptionBroker     `json:"broker"`
	Password      *string                `json:"password"`
	Token         *string                `json:"token"`
	Topics        []string               `json:"topics"`
	Config        SubscriptionConfig     `json:"config"`
	Relabel       []ingest.RelabelConfig `json:"relabel"`
	EnvironmentID string                 `json:"environmentId"`
	Enabled       bool                   `json:"enabled"`
	Version       int                    `json:"version"`
}

// SubscriptionPreviewInput asks what a subscription would keep. With
// Messages they are mapped again without listening.
type SubscriptionPreviewInput struct {
	SubscriptionInput
	// ID is the subscription being edited, whose stored secrets are used.
	ID       string            `json:"id"`
	Messages []PreviewedSample `json:"messages"`
}

// PreviewedSample is a message heard for a preview.
type PreviewedSample struct {
	Topic string    `json:"topic"`
	Body  string    `json:"body"`
	At    time.Time `json:"at"`
}

// PreviewedMessage is a message and what it becomes.
type PreviewedMessage struct {
	PreviewedSample
	Rows  []PreviewRow `json:"rows"`
	Error string       `json:"error,omitempty"`
}

// SubscriptionPreview is what a listen heard.
type SubscriptionPreview struct {
	Messages []PreviewedMessage `json:"messages"`
	Seconds  int                `json:"seconds"`
}

const (
	previewSeconds  = 10
	previewMessages = 20
	previewBody     = 64 << 10
)

func (m *Module) registerSubscriptions(private *http.ServeMux) {
	private.HandleFunc("GET /api/observe/subscriptions", m.listSubscriptions)
	private.HandleFunc("POST /api/observe/subscriptions", m.createSubscription)
	private.HandleFunc("POST /api/observe/subscriptions/preview", m.previewSubscription)
	private.HandleFunc("PUT /api/observe/subscriptions/{id}", m.updateSubscription)
	private.HandleFunc("DELETE /api/observe/subscriptions/{id}", m.deleteSubscription)
}

func (m *Module) loadSubscriptions(ctx context.Context, where string, args ...any) ([]Subscription, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text, name, kind, broker, sealed, run_as, topics, config, relabel, coalesce(environment_id::text,''), enabled, status, created_by, version
		FROM obs_subscriptions `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Subscription{}
	for rows.Next() {
		var s Subscription
		var broker, sealed, topics, config, relabel, status []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.Kind, &broker, &sealed, &s.runAs, &topics, &config, &relabel, &s.EnvironmentID, &s.Enabled, &status, &s.CreatedBy, &s.Version); err != nil {
			return nil, err
		}
		for _, x := range []struct {
			from []byte
			to   any
		}{{broker, &s.Broker}, {sealed, &s.sealed}, {topics, &s.Topics}, {config, &s.Config}, {relabel, &s.Relabel}, {status, &s.Status}} {
			if err := json.Unmarshal(x.from, x.to); err != nil {
				return nil, err
			}
		}
		s.Auth = map[string]bool{}
		for k := range s.sealed {
			s.Auth[k] = true
		}
		if !s.Enabled {
			s.Status = SubscriptionStatus{State: "off", LastMessage: s.Status.LastMessage}
		} else if s.Status.State == "" || s.Status.State == "off" {
			s.Status.State = "connecting"
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) listSubscriptions(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	list, err := m.loadSubscriptions(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Subscriptions could not be read")
		return
	}
	platform.JSON(w, 200, list)
}

// checkMapping checks what is kept, and fills in what a subscription does
// not ask for.
func (in *SubscriptionInput) checkMapping() error {
	if in.Config.Mapping.Format == "" {
		in.Config.Mapping.Format = "auto"
	}
	if f := in.Config.Mapping.Format; f != "auto" && f != "json" && f != "ndjson" {
		return errors.New("config.mapping.format: auto, json or ndjson")
	}
	if err := in.Config.Mapping.Check(); err != nil {
		return err
	}
	if err := ingest.ValidateRelabel(in.Relabel); err != nil {
		return fmt.Errorf("relabel: %w", err)
	}
	if in.Relabel == nil {
		in.Relabel = []ingest.RelabelConfig{}
	}
	return nil
}

// check validates everything but the name.
func (in *SubscriptionInput) check() error {
	if !slices.Contains([]string{"mqtt", "kafka", "nats"}, in.Kind) {
		return errors.New("kind: mqtt, kafka or nats")
	}
	if len(in.Topics) == 0 || len(in.Topics) > 50 {
		return errors.New("topics: 1 to 50")
	}
	for i, t := range in.Topics {
		p, err := subscribe.ParseTopic(in.Kind, t)
		if err != nil {
			return fmt.Errorf("topics: %w", err)
		}
		in.Topics[i] = p.Text
	}
	b := &in.Broker
	if b.ConnectionID != "" {
		if in.Kind == "nats" {
			return errors.New("broker: NATS has no Connection type; enter its address")
		}
		*b = SubscriptionBroker{WorkspaceID: b.WorkspaceID, ConnectionID: b.ConnectionID}
		in.Password, in.Token = nil, nil
	} else {
		b.WorkspaceID, b.ConnectionName = "", ""
		addresses, err := subscribe.ParseAddresses(in.Kind, b.Addresses, b.TLS)
		if err != nil {
			return fmt.Errorf("broker.addresses: %w", err)
		}
		if len(addresses) == 0 {
			return errors.New("broker: choose a Connection or enter an address")
		}
		if in.Kind == "mqtt" && len(addresses) > 1 {
			return errors.New("broker.addresses: one address for MQTT")
		}
		b.Addresses = strings.Join(addresses, ", ")
		if in.Kind != "kafka" {
			b.SASL = ""
		} else if b.SASL == "" {
			b.SASL = "none"
		} else if !slices.Contains([]string{"none", "plain", "scram-sha-256", "scram-sha-512"}, b.SASL) {
			return errors.New("broker.sasl: none, plain, scram-sha-256 or scram-sha-512")
		}
	}
	if in.Kind != "kafka" {
		in.Config.Group, in.Config.FromStart = "", false
	}
	if len(in.Config.Group) > 200 {
		return errors.New("config.group: at most 200 characters")
	}
	if in.Config.MaxPerSecond < 0 || in.Config.MaxPerSecond > 100000 {
		return errors.New("config.maxPerSecond: 0 (no limit) to 100000")
	}
	if in.EnvironmentID != "" {
		if _, err := uuid.Parse(in.EnvironmentID); err != nil {
			return errors.New("environmentId: a Server's ID")
		}
	}
	return in.checkMapping()
}

// secrets returns the sealed secrets after in, given the stored ones, and
// whether any is new. Stored secrets stay with the address they were
// entered for: another address, user or a connection without TLS needs
// them again.
func (m *Module) subscriptionSecrets(in *SubscriptionInput, id string, old *Subscription) (map[string]string, bool, error) {
	sealed := map[string]string{}
	if in.Broker.ConnectionID != "" {
		return sealed, false, nil
	}
	given := map[string]*string{"password": in.Password, "token": in.Token}
	if in.Kind != "nats" {
		given["token"] = new(string)
	}
	changed := false
	for _, name := range slices.Sorted(maps.Keys(given)) {
		v := given[name]
		if v == nil {
			if old == nil || old.sealed[name] == "" {
				continue
			}
			o, n := old.Broker, in.Broker
			if old.Kind != in.Kind || o.Addresses != n.Addresses || o.User != n.User || (o.TLS && !n.TLS) || (o.SASL != n.SASL && n.SASL == "plain") {
				return nil, false, fmt.Errorf("%s: enter it again, because the broker it was saved for changed", name)
			}
			sealed[name] = old.sealed[name]
			continue
		}
		if *v != "" {
			sealed[name] = m.Vault.SealFor(subscriptionPurpose+"."+name, id, *v)
			changed = true
		}
	}
	return sealed, changed, nil
}

func (m *Module) saveSubscription(w http.ResponseWriter, r *http.Request, old *Subscription) {
	var in SubscriptionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !nameRe.MatchString(in.Name) {
		platform.Error(w, 400, "name: 1–80 letters, digits, spaces and . _ - ( ) /")
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := uuid.NewString()
	if old != nil {
		id = old.ID
	}
	sealed, secretChange, err := m.subscriptionSecrets(&in, id, old)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	private := in.Broker.AllowPrivate && (old == nil || !old.Broker.AllowPrivate || old.Broker.Addresses != in.Broker.Addresses)
	if (secretChange || private) && !m.stepUp(w, r) {
		return
	}
	u := user(r)
	// It reads its Connection as whoever saved it last, so that person must
	// be able to use it.
	if in.Broker.ConnectionID != "" {
		name, err := m.checkConnection(r.Context(), u.ID, in.Name, in.Kind, in.Broker)
		if err != nil {
			platform.Error(w, 400, "broker: "+err.Error())
			return
		}
		in.Broker.ConnectionName = name
	}
	broker, _ := json.Marshal(in.Broker)
	sb, _ := json.Marshal(sealed)
	topics, _ := json.Marshal(in.Topics)
	config, _ := json.Marshal(in.Config)
	relabel, _ := json.Marshal(in.Relabel)
	if old == nil {
		_, err = m.DB.Exec(r.Context(), `INSERT INTO obs_subscriptions(id,name,kind,broker,sealed,run_as,topics,config,relabel,environment_id,enabled,created_by)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,nullif($10,'')::uuid,$11,$12)`,
			id, in.Name, in.Kind, broker, sb, u.ID, topics, config, relabel, in.EnvironmentID, in.Enabled, u.Username)
	} else {
		ct, uerr := m.DB.Exec(r.Context(), `UPDATE obs_subscriptions SET name=$2,kind=$3,broker=$4,sealed=$5,run_as=$6,topics=$7,config=$8,relabel=$9,
			environment_id=nullif($10,'')::uuid,enabled=$11,version=version+1,updated_at=now() WHERE id=$1 AND version=$12`,
			id, in.Name, in.Kind, broker, sb, u.ID, topics, config, relabel, in.EnvironmentID, in.Enabled, in.Version)
		if err = uerr; err == nil && ct.RowsAffected() == 0 {
			platform.Error(w, 409, "The subscription changed elsewhere; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 400, "The subscription could not be saved (names are unique)")
		return
	}
	action, status := "observability.subscription.update", 200
	if old == nil {
		action, status = "observability.subscription.create", 201
	}
	m.audit(r, action, "subscription:"+id, "success", map[string]any{"name": in.Name, "kind": in.Kind, "connection": in.Broker.ConnectionID, "addresses": in.Broker.Addresses,
		"topics": in.Topics, "allowPrivate": in.Broker.AllowPrivate, "credentialsChanged": secretChange, "enabled": in.Enabled})
	if list, err := m.loadSubscriptions(r.Context(), `WHERE id=$1`, id); err == nil && len(list) == 1 {
		platform.JSON(w, status, list[0])
		return
	}
	platform.JSON(w, status, map[string]string{"id": id})
}

func (m *Module) createSubscription(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	m.saveSubscription(w, r, nil)
}

func (m *Module) updateSubscription(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	list, err := m.loadSubscriptions(r.Context(), `WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "Subscription not found")
		return
	}
	m.saveSubscription(w, r, &list[0])
}

func (m *Module) deleteSubscription(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var name string
	if err := m.DB.QueryRow(r.Context(), `DELETE FROM obs_subscriptions WHERE id::text=$1 RETURNING name`, r.PathValue("id")).Scan(&name); err != nil {
		platform.Error(w, 404, "Subscription not found")
		return
	}
	m.audit(r, "observability.subscription.delete", "subscription:"+r.PathValue("id"), "success", map[string]any{"name": name})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// previewSubscription listens for a moment and shows what the messages
// become. Nothing is stored, and the broker keeps no trace of it.
func (m *Module) previewSubscription(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in SubscriptionPreviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Messages != nil {
		if len(in.Messages) > previewMessages {
			platform.Error(w, 400, fmt.Sprintf("messages: at most %d", previewMessages))
			return
		}
		if err := in.checkMapping(); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		topics, err := parseTopics(in.Kind, in.Topics)
		if err != nil {
			platform.Error(w, 400, "topics: "+err.Error())
			return
		}
		platform.JSON(w, 200, SubscriptionPreview{Messages: previewed(&in.SubscriptionInput, topics, in.Messages)})
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var old *Subscription
	id := uuid.NewString()
	if in.ID != "" {
		list, err := m.loadSubscriptions(r.Context(), `WHERE id::text=$1`, in.ID)
		if err != nil || len(list) == 0 {
			platform.Error(w, 404, "Subscription not found")
			return
		}
		old, id = &list[0], list[0].ID
	}
	sealed, secretChange, err := m.subscriptionSecrets(&in.SubscriptionInput, id, old)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	private := in.Broker.AllowPrivate && (old == nil || !old.Broker.AllowPrivate || old.Broker.Addresses != in.Broker.Addresses)
	if (secretChange || private) && !m.stepUp(w, r) {
		return
	}
	s := Subscription{ID: id, Name: in.Name, Kind: in.Kind, Broker: in.Broker, sealed: sealed, runAs: user(r).ID}
	ctx, cancel := context.WithTimeout(r.Context(), (previewSeconds+15)*time.Second)
	defer cancel()
	b, done, err := m.broker(ctx, s)
	if err != nil {
		platform.Error(w, 400, "broker: "+err.Error())
		return
	}
	topics, err := parseTopics(in.Kind, in.Topics)
	if err != nil {
		platform.Error(w, 400, "topics: "+err.Error())
		return
	}
	heard := []PreviewedSample{}
	var ready sync.Once
	connected := false
	err = subscribe.Listen(ctx, b, subscribe.Options{Topics: topics, Ready: func() {
		ready.Do(func() {
			connected = true
			time.AfterFunc(previewSeconds*time.Second, cancel)
		})
	}}, func(_ context.Context, msgs []subscribe.Message) error {
		for _, x := range msgs {
			if len(heard) < previewMessages && len(x.Body) <= previewBody {
				heard = append(heard, PreviewedSample{Topic: x.Topic, Body: string(x.Body), At: x.At.UTC()})
			}
		}
		if len(heard) >= previewMessages {
			cancel()
		}
		return nil
	})
	if err == nil && !connected {
		err = errors.New("the broker did not answer in time")
	}
	done(err)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		platform.Error(w, 502, "Could not listen: "+err.Error())
		return
	}
	platform.JSON(w, 200, SubscriptionPreview{Messages: previewed(&in.SubscriptionInput, topics, heard), Seconds: previewSeconds})
}

func parseTopics(kind string, texts []string) ([]subscribe.Topic, error) {
	out := []subscribe.Topic{}
	for _, t := range texts {
		p, err := subscribe.ParseTopic(kind, t)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func previewed(in *SubscriptionInput, topics []subscribe.Topic, heard []PreviewedSample) []PreviewedMessage {
	out := []PreviewedMessage{}
	for _, h := range heard {
		p := PreviewedMessage{PreviewedSample: h}
		labels, _ := subscribe.Labels(topics, h.Topic)
		b, rep := mapMessage(in.Config.Mapping, in.Relabel, labels, []byte(h.Body), h.At)
		p.Rows = previewRows(b)
		if len(rep.Rejections) > 0 {
			p.Error = rep.Rejections[0].Reason
		}
		out = append(out, p)
	}
	return out
}

// mapMessage is what one message becomes.
func mapMessage(mapping ingest.Mapping, relabel []ingest.RelabelConfig, labels map[string]string, body []byte, at time.Time) (ingest.Batch, ingest.PushReport) {
	b, rep, err := mapping.Apply(body, "", at)
	if err != nil {
		rep.Reject(0, err.Error(), string(body[:min(len(body), 200)]))
		return ingest.Batch{}, rep
	}
	b.AddLabels(labels)
	relabelBatch(&b, relabel, &rep)
	return b, rep
}

func (m *Module) connectionUse(userID, name string, b SubscriptionBroker) credentials.Use {
	return credentials.Use{Workspace: b.WorkspaceID, UserID: userID, Flow: "Observe subscription " + name, Node: "Observe", Credential: b.ConnectionID}
}

// checkConnection reads a Connection as a person, and returns its name.
func (m *Module) checkConnection(ctx context.Context, userID, name, kind string, b SubscriptionBroker) (string, error) {
	if m.Connections == nil {
		return "", errors.New("Connections are not part of this edition; enter the broker's address")
	}
	use := m.connectionUse(userID, name, b)
	res, err := m.Connections.Resource(ctx, use, kind)
	if m.ConnectionUsed != nil {
		m.ConnectionUsed(context.WithoutCancel(ctx), use, err)
	}
	if err != nil {
		return "", err
	}
	return res.Name, nil
}

// broker opens a subscription's broker. done records the use of its
// Connection, with the first outcome of connecting.
func (m *Module) broker(ctx context.Context, s Subscription) (subscribe.Broker, func(error), error) {
	var once sync.Once
	done := func(error) {}
	b := subscribe.Broker{Kind: s.Kind}
	addresses, private := s.Broker.Addresses, s.Broker.AllowPrivate
	if s.Broker.ConnectionID != "" {
		if m.Connections == nil {
			return b, done, errors.New("Connections are not part of this edition; enter the broker's address")
		}
		use := m.connectionUse(s.runAs, s.Name, s.Broker)
		done = func(err error) {
			once.Do(func() {
				if m.ConnectionUsed != nil {
					m.ConnectionUsed(context.WithoutCancel(ctx), use, err)
				}
			})
		}
		res, err := m.Connections.Resource(ctx, use, s.Kind)
		if err != nil {
			done(err)
			return b, done, err
		}
		str := func(k string) string { v, _ := res.Values[k].(string); return v }
		b.User, b.Password, b.SASL = str("user"), str("password"), strings.ToLower(str("sasl"))
		b.TLS, _ = res.Values["tls"].(bool)
		addresses, private = str("brokers"), res.AdminSaved
		if s.Kind == "mqtt" {
			addresses = joinPort(str("host"), res.Values["port"])
		}
	} else {
		b.User, b.TLS, b.SASL = s.Broker.User, s.Broker.TLS, s.Broker.SASL
		for name, to := range map[string]*string{"password": &b.Password, "token": &b.Token} {
			v := s.sealed[name]
			if v == "" {
				continue
			}
			plain, _, err := m.Vault.OpenFor(subscriptionPurpose+"."+name, s.ID, v)
			if err != nil {
				return b, done, fmt.Errorf("the stored %s could not be opened; enter it again", name)
			}
			*to = plain
		}
	}
	var err error
	if b.Addresses, err = subscribe.ParseAddresses(s.Kind, addresses, b.TLS); err != nil {
		done(err)
		return b, done, err
	}
	b.Dial = guard.DialContext(guard.Options{AllowPrivate: private})
	return b, done, nil
}

// joinPort is a Connection's host with its port, which may be left out.
func joinPort(host string, port any) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	switch p := port.(type) {
	case float64:
		if p > 0 {
			return fmt.Sprintf("%s:%d", host, int(p))
		}
	case json.Number:
		return host + ":" + p.String()
	case int:
		if p > 0 {
			return fmt.Sprintf("%s:%d", host, p)
		}
	}
	return host
}

// listenerName identifies a subscription to its broker. MQTT 3.1.1 brokers
// need only accept client IDs of up to 23 characters.
func listenerName(id string) string { return "wmi-" + strings.ReplaceAll(id, "-", "")[:18] }

// subscriber runs one subscription.
type subscriber struct {
	sub    Subscription
	cancel context.CancelFunc
	ended  chan struct{}

	mu sync.Mutex
	st SubscriptionStatus
	// minute counts the messages of each of the last 60 seconds.
	minute [60]struct {
		at int64
		n  int
	}
	saved string
	// last is the broker it last connected to, to end its session there.
	last subscribe.Broker
}

func (s *subscriber) set(state, problem string, next time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.State, s.st.Error, s.st.NextTry = state, problem, nil
	if !next.IsZero() {
		n := next.UTC().Truncate(time.Second)
		s.st.NextTry = &n
	}
}

func (s *subscriber) count(n int, rep ingest.PushReport) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	at := now.UTC().Truncate(time.Second)
	s.st.LastMessage = &at
	s.st.Messages += int64(n)
	s.st.Accepted += int64(rep.Accepted)
	s.st.Rejected += int64(rep.Rejected)
	s.st.Recent = append(s.st.Recent, rep.Rejections...)
	if n := len(s.st.Recent); n > 10 {
		s.st.Recent = slices.Clone(s.st.Recent[n-10:])
	}
	slot := &s.minute[now.Unix()%60]
	if slot.at != now.Unix() {
		slot.at, slot.n = now.Unix(), 0
	}
	slot.n += n
}

func (s *subscriber) status() SubscriptionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.st
	st.PerMinute = 0
	for _, x := range s.minute {
		if time.Now().Unix()-x.at < 60 {
			st.PerMinute += x.n
		}
	}
	st.Recent = slices.Clone(st.Recent)
	return st
}

// sameSession says whether a changed subscription may keep its place in an
// MQTT broker's queue.
func sameSession(a, b Subscription) bool {
	return b.Enabled && a.Kind == b.Kind && a.Broker == b.Broker && slices.Equal(a.Topics, b.Topics)
}

// subscribeLoop keeps the enabled subscriptions listening on the active
// Core: it starts new ones, starts changed ones again and stops the rest.
func (m *Module) subscribeLoop(ctx context.Context) {
	running := map[string]*subscriber{}
	stop := func(id string, forget bool) {
		s := running[id]
		delete(running, id)
		s.cancel()
		<-s.ended
		if forget && s.last.Kind == "mqtt" {
			c, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			if err := subscribe.Forget(c, s.last, listenerName(id)); err != nil {
				slog.WarnContext(ctx, "Observe: a broker may keep messages for a subscription that ended", "subscription", s.sub.Name, "error", err)
			}
		}
	}
	defer func() {
		for id := range running {
			stop(id, false)
		}
	}()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for tick := 0; ; tick++ {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		want := map[string]Subscription{}
		list, err := m.loadSubscriptions(ctx, "")
		if err != nil {
			continue
		}
		known := map[string]Subscription{}
		for _, s := range list {
			known[s.ID] = s
			if s.Enabled && m.Current().Enabled {
				want[s.ID] = s
			}
		}
		for id, s := range running {
			if w, ok := want[id]; !ok || w.Version != s.sub.Version {
				now, exists := known[id]
				// Turned off as a whole, brokers keep their messages.
				stop(id, !exists || !sameSession(s.sub, now))
			}
		}
		for id, s := range want {
			if running[id] != nil {
				continue
			}
			c, cancel := context.WithCancel(ctx)
			sr := &subscriber{sub: s, cancel: cancel, ended: make(chan struct{}), st: SubscriptionStatus{State: "connecting", LastMessage: s.Status.LastMessage}}
			running[id] = sr
			go m.runSubscription(c, sr)
		}
		for id, s := range running {
			st := s.status()
			// A change of state shows at once, and counts every 10 s.
			key := st.State + st.Error
			if key == s.saved && tick%10 != 0 {
				continue
			}
			b, _ := json.Marshal(st)
			ct, err := m.DB.Exec(ctx, `UPDATE obs_subscriptions SET status=$2 WHERE id=$1 AND version=$3 AND status<>$2::jsonb`, id, b, s.sub.Version)
			if err != nil {
				continue
			}
			s.saved = key
			if ct.RowsAffected() > 0 {
				m.publishSoon("/observe/subscriptions")
			}
		}
	}
}

// runSubscription listens until ctx ends, connecting again after 1 s, then
// twice as long each time up to a minute. A Connection that may not be used
// is asked for less often, because each refusal is audited.
func (m *Module) runSubscription(ctx context.Context, s *subscriber) {
	defer close(s.ended)
	wait, refusedWait := time.Second, time.Minute
	for ctx.Err() == nil {
		s.set("connecting", s.status().Error, time.Time{})
		started := time.Now()
		refused, err := m.listenOnce(ctx, s)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("the broker ended the connection")
		}
		if time.Since(started) > time.Minute {
			wait = time.Second
		}
		pause := wait
		wait = min(2*wait, time.Minute)
		if refused {
			pause = refusedWait
			refusedWait = min(2*refusedWait, 15*time.Minute)
		} else {
			refusedWait = time.Minute
		}
		s.set("retrying", err.Error(), time.Now().Add(pause))
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// listenOnce listens until the connection ends. refused says its broker
// could not even be read.
func (m *Module) listenOnce(ctx context.Context, s *subscriber) (refused bool, err error) {
	b, done, err := m.broker(ctx, s.sub)
	if err != nil {
		return true, err
	}
	s.last = b
	topics, err := parseTopics(s.sub.Kind, s.sub.Topics)
	if err != nil {
		return true, err
	}
	cfg := s.sub.Config
	from := ingest.Sender{Environment: s.sub.EnvironmentID, Source: s.sub.Kind + ":" + s.sub.Name}
	opts := subscribe.Options{Name: listenerName(s.sub.ID), Group: cfg.Group, Topics: topics, FromStart: cfg.FromStart,
		Ready: func() {
			done(nil)
			s.set("connected", "", time.Time{})
		},
		Lost: func(n int) {
			s.mu.Lock()
			s.st.Dropped += int64(n)
			s.mu.Unlock()
		}}
	err = subscribe.Listen(ctx, b, opts, func(ctx context.Context, msgs []subscribe.Message) error {
		var rep ingest.PushReport
		batches := make([]ingest.Batch, 0, len(msgs))
		for _, x := range msgs {
			b, r := mapMessage(cfg.Mapping, s.sub.Relabel, x.Labels, x.Body, x.At)
			for i := range r.Rejections {
				r.Rejections[i].Reason = x.Topic + ": " + r.Rejections[i].Reason
			}
			rep.Merge(r)
			batches = append(batches, b)
		}
		b := ingest.Merge(batches)
		if len(b.Series)+len(b.Logs) > 0 {
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if err := m.write(c, from, b); err != nil {
				return errors.New("storage is unavailable")
			}
		}
		s.count(len(msgs), rep)
		if cfg.MaxPerSecond > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(len(msgs)) * time.Second / time.Duration(cfg.MaxPerSecond)):
			}
		}
		return nil
	})
	done(err)
	return false, err
}
