package flows

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform/valkey"
)

// The Redis node reads and writes keys of a Redis or Valkey server and
// publishes messages; the Redis Trigger starts a run for each message on
// its channels. Both use Core's own RESP client (internal/platform/valkey)
// with a redis Connection Resource.

func init() {
	registerNode(redisNode{})
	registerNode(redisTrigger{})
	protocolTypes["core.redis"] = true
}

var (
	redisOperations = []string{"get", "set", "delete", "incr", "keys", "publish"}
	redisConditions = []string{"always", "notExists", "exists"}
)

const (
	defaultRedisTimeout = 30
	maxRedisTimeout     = 300
	defaultRedisKeys    = 1000
)

type redisNode struct{}

func (redisNode) Spec() NodeSpec {
	keyed := show("operation", []string{"get", "set", "delete", "incr"})
	return NodeSpec{Type: "core.redis", Version: 1, Title: "Redis", Group: "core", Mode: "once", Icon: "database", Docs: "flow-nodes/redis.md",
		Description: "Gets, sets, deletes and increments keys of a Redis or Valkey server, lists keys by pattern, and publishes messages to a channel.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Redis", Types: []string{"redis"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: redisOperations, Default: "get", Required: true, Choices: []Choice{
				{Value: "get", Label: "Get"}, {Value: "set", Label: "Set"}, {Value: "delete", Label: "Delete"},
				{Value: "incr", Label: "Increment"}, {Value: "keys", Label: "List Keys"}, {Value: "publish", Label: "Publish"}}},
			{Name: "key", Label: "Key", Type: "string", ShowWhen: keyed, Description: "Such as {{ $json.id }}."},
			{Name: "value", Label: "Value", Type: "string", ShowWhen: show("operation", "set"),
				Description: "Text is stored as it is, and other values as JSON."},
			{Name: "expire", Label: "Expire after (seconds)", Type: "number", ShowWhen: show("operation", []string{"set", "incr"}),
				Description: "Empty or 0 keeps the key until it is deleted. With Increment, it is set when the key is new."},
			{Name: "condition", Label: "Set", Type: "options", Options: redisConditions, Default: "always", ShowWhen: show("operation", "set"), Choices: []Choice{
				{Value: "always", Label: "Always"}, {Value: "notExists", Label: "Only if the key is new"}, {Value: "exists", Label: "Only if the key exists"}}},
			{Name: "by", Label: "Increment by", Type: "number", Default: 1, ShowWhen: show("operation", "incr"), Description: "A whole number; negative counts down."},
			{Name: "field", Label: "Put the value in", Type: "string", Default: "value", ShowWhen: show("operation", "get"),
				Description: "The item field the value goes into; the item's other fields stay."},
			{Name: "parseJSON", Label: "Parse JSON", Type: "boolean", Default: true, ShowWhen: show("operation", []string{"get", "keys"}),
				Description: "Read values that hold JSON as JSON, rather than as text."},
			{Name: "pattern", Label: "Pattern", Type: "string", Default: "*", ShowWhen: show("operation", "keys"),
				Description: "Keys to list, with * and ? wildcards, such as session:*."},
			{Name: "withValues", Label: "Include values", Type: "boolean", ShowWhen: show("operation", "keys")},
			{Name: "limit", Label: "Limit", Type: "number", Default: defaultRedisKeys, ShowWhen: show("operation", "keys"), Description: "Up to 10,000 keys for each item."},
			{Name: "channel", Label: "Channel", Type: "string", ShowWhen: show("operation", "publish")},
			{Name: "message", Label: "Message", Type: "string", ShowWhen: show("operation", "publish"),
				Description: "Text is sent as it is, and other values as JSON. Empty sends the item as JSON."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultRedisTimeout, Description: "For the whole node run, up to 300.", Advanced: true},
		}}
}

func (redisNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (redisNode) Check(n *Node, problem func(string, ...any)) {
	op := optionOr(n, "operation", "get")
	checkOption(n, "operation", redisOperations, problem)
	checkOption(n, "condition", redisConditions, problem)
	if credentialRef(n, "credential") == "" {
		problem("choose the Redis server")
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxRedisTimeout) {
		problem("a timeout is 1 to %d seconds", maxRedisTimeout)
	}
	switch op {
	case "get", "set", "delete", "incr":
		if strings.TrimSpace(paramString(n, "key")) == "" {
			problem("name the key")
		}
	case "keys":
		if l, ok := n.Parameters["limit"].(float64); ok && (l < 1 || l > maxNodeItems) {
			problem("a limit is 1 to %d", maxNodeItems)
		}
	case "publish":
		if strings.TrimSpace(paramString(n, "channel")) == "" {
			problem("name the channel")
		}
	}
	if e, ok := n.Parameters["expire"].(float64); ok && (e < 0 || e != float64(int64(e))) {
		problem("expire after a whole number of seconds")
	}
}

// redisOptions opens the node's redis resource as client options.
func (c *NodeCall) redisOptions(ctx context.Context, timeout time.Duration) (valkey.Options, *protoRes, error) {
	p, err := c.openProto(ctx, "redis")
	if err != nil {
		return valkey.Options{}, nil, err
	}
	host, port, err := p.address(6379)
	if err != nil {
		return valkey.Options{}, nil, err
	}
	db := p.number("database", 0)
	if db < 0 {
		return valkey.Options{}, nil, fmt.Errorf("resource %s: database %d is not 0 or more", p.Name, db)
	}
	o := valkey.Options{Address: hostPort(host, port), Username: p.text("user"), Password: p.text("password"), Database: db,
		Timeout: timeout, Dial: p.dial(ctx, host, timeout)}
	if p.flag("tls") {
		o.TLS = p.tls(host)
	}
	return o, p, nil
}

func (redisNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	n := c.Node
	op := optionOr(n, "operation", "get")
	if !slices.Contains(redisOperations, op) {
		return nil, fmt.Errorf("unknown operation %q", op)
	}
	timeout := timeoutParam(n, defaultRedisTimeout, maxRedisTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	opts, res, err := c.redisOptions(ctx, timeout)
	if err != nil {
		return nil, err
	}
	cl := valkey.New(opts)
	defer cl.Close()
	out, changed, err := c.redisOperation(ctx, cl, op)
	err = res.scrub(err)
	if op != "get" && op != "keys" {
		c.r.changed(ctx, c, "redis."+op, res.ID, err, map[string]any{"resource": res.Name, "commands": changed})
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", res.Name, err)
	}
	c.Logf("%s on %s: %d item(s)", op, res.Name, len(out))
	return one(out), nil
}

// redisOperation runs the operation for each input item; changed counts
// the commands that wrote.
func (c *NodeCall) redisOperation(ctx context.Context, cl *valkey.Client, op string) ([]Item, int, error) {
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	out := []Item{}
	changed := 0
	add := func(i int, j map[string]any) error {
		out = append(out, Item{JSON: j, PairedItem: []Pair{{Item: i}}})
		if len(out) > maxNodeItems {
			return fmt.Errorf("the node would output more than %d items", maxNodeItems)
		}
		return nil
	}
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, changed, itemError(len(in), i, err)
		}
		key := str(p["key"])
		parse := p["parseJSON"] != false
		switch op {
		case "get":
			v, err := cl.Do(ctx, "GET", key)
			if err != nil {
				return nil, changed, itemError(len(in), i, err)
			}
			j := make(map[string]any, len(it.JSON)+1)
			for k, x := range it.JSON {
				j[k] = x
			}
			field := cmpOr(strings.TrimSpace(str(p["field"])), "value")
			if s, ok := v.(string); ok {
				setField(j, field, decodePayload([]byte(s), parse), true)
			} else {
				setField(j, field, nil, true)
			}
			err = add(i, j)
		case "set":
			b, err := encodePayload(p["value"])
			if err != nil {
				return nil, changed, itemError(len(in), i, err)
			}
			args := []string{"SET", key, string(b)}
			if e := intParam(p, "expire", 0); e > 0 {
				args = append(args, "EX", strconv.Itoa(e))
			}
			switch cmpOr(str(p["condition"]), "always") {
			case "notExists":
				args = append(args, "NX")
			case "exists":
				args = append(args, "XX")
			}
			v, err := cl.Do(ctx, args...)
			changed++
			if err != nil {
				return nil, changed, itemError(len(in), i, err)
			}
			err = add(i, map[string]any{"key": key, "set": v != nil})
		case "delete":
			v, err := cl.Do(ctx, "DEL", key)
			changed++
			if err != nil {
				return nil, changed, itemError(len(in), i, err)
			}
			err = add(i, map[string]any{"key": key, "deleted": v})
		case "incr":
			by := intParam(p, "by", 1)
			v, err := cl.Do(ctx, "INCRBY", key, strconv.Itoa(by))
			changed++
			if err != nil {
				return nil, changed, itemError(len(in), i, err)
			}
			// A new key's value is the increment: give it its expiry.
			if e := intParam(p, "expire", 0); e > 0 && v == int64(by) {
				if _, err := cl.Do(ctx, "EXPIRE", key, strconv.Itoa(e)); err != nil {
					return nil, changed, itemError(len(in), i, err)
				}
			}
			err = add(i, map[string]any{"key": key, "value": v})
		case "keys":
			keys, err := redisScan(ctx, cl, cmpOr(str(p["pattern"]), "*"), min(max(intParam(p, "limit", defaultRedisKeys), 1), maxNodeItems))
			if err != nil {
				return nil, changed, itemError(len(in), i, err)
			}
			var vals []any
			if p["withValues"] == true && len(keys) > 0 {
				for start := 0; start < len(keys); start += 500 {
					v, err := cl.Do(ctx, append([]string{"MGET"}, keys[start:min(start+500, len(keys))]...)...)
					if err != nil {
						return nil, changed, itemError(len(in), i, err)
					}
					list, _ := v.([]any)
					vals = append(vals, list...)
				}
			}
			for k, key := range keys {
				j := map[string]any{"key": key}
				if k < len(vals) {
					if s, ok := vals[k].(string); ok {
						j["value"] = decodePayload([]byte(s), parse)
					} else {
						j["value"] = nil
					}
				}
				if err := add(i, j); err != nil {
					return nil, changed, err
				}
			}
		case "publish":
			msg := p["message"]
			if s, ok := msg.(string); msg == nil || ok && s == "" {
				msg = it.JSON
			}
			b, err := encodePayload(msg)
			if err != nil {
				return nil, changed, itemError(len(in), i, err)
			}
			ch := strings.TrimSpace(str(p["channel"]))
			if ch == "" {
				return nil, changed, itemError(len(in), i, errors.New("name the channel"))
			}
			v, err := cl.Do(ctx, "PUBLISH", ch, string(b))
			changed++
			if err != nil {
				return nil, changed, itemError(len(in), i, err)
			}
			err = add(i, map[string]any{"channel": ch, "receivers": v})
		}
		if err != nil {
			return nil, changed, err
		}
	}
	return out, changed, nil
}

// redisScan lists up to limit keys that match pattern with SCAN, which,
// unlike KEYS, does not hold up the server.
func redisScan(ctx context.Context, cl *valkey.Client, pattern string, limit int) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	cursor := "0"
	for {
		v, err := cl.Do(ctx, "SCAN", cursor, "MATCH", pattern, "COUNT", "1000")
		if err != nil {
			return nil, err
		}
		parts, _ := v.([]any)
		if len(parts) != 2 {
			return nil, errors.New("unexpected SCAN reply")
		}
		cursor, _ = parts[0].(string)
		keys, _ := parts[1].([]any)
		for _, k := range keys {
			// SCAN may return a key more than once.
			if s, ok := k.(string); ok && !seen[s] {
				seen[s] = true
				out = append(out, s)
				if len(out) == limit {
					slices.Sort(out)
					return out, nil
				}
			}
		}
		if cursor == "0" || cursor == "" {
			slices.Sort(out)
			return out, nil
		}
	}
}

// --- Redis Trigger ---------------------------------------------------------

type redisTrigger struct{}

func (redisTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.redis", Version: 1, Title: "Redis Trigger", Group: "trigger", Trigger: true, Mode: "once", Icon: "database", Docs: "flow-nodes/redis-trigger.md",
		Description: "Starts a run for each message published on Redis or Valkey channels.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Redis", Types: []string{"redis"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "channels", Label: "Channels", Type: "fieldList", Required: true,
				Description: "Channels to subscribe to. A name with *, ? or [ is a pattern, such as orders.*."},
			{Name: "parseJSON", Label: "Parse JSON", Type: "boolean", Default: true, Description: "Read messages that hold JSON as JSON, rather than as text."},
		}}
}

func (redisTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }

func (redisTrigger) Check(n *Node, problem func(string, ...any)) {
	if credentialRef(n, "credential") == "" {
		problem("choose the Redis server")
	}
	if len(splitList(n.Parameters["channels"])) == 0 {
		problem("name a channel")
	}
}

func (redisTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return listenerTrigger(c), nil
}

// redisChannels splits channels into names and patterns.
func redisChannels(v any) (channels, patterns []string) {
	for _, ch := range splitList(v) {
		if strings.ContainsAny(ch, "*?[") {
			patterns = append(patterns, ch)
		} else {
			channels = append(channels, ch)
		}
	}
	return channels, patterns
}

func (redisTrigger) listen(ctx context.Context, l *listenCall) error {
	p, err := l.Params()
	if err != nil {
		return err
	}
	channels, patterns := redisChannels(p["channels"])
	if len(channels)+len(patterns) == 0 {
		return errors.New("name a channel")
	}
	opts, res, err := l.redisOptions(ctx, 30*time.Second)
	if err != nil {
		return err
	}
	parse := p["parseJSON"] != false
	lctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	err = valkey.Listen(lctx, opts, channels, patterns, l.connected, func(channel, pattern, message string) {
		item := map[string]any{"channel": channel, "payload": decodePayload([]byte(message), parse)}
		if pattern != "" {
			item["pattern"] = pattern
		}
		if err := l.emit(lctx, item); err != nil {
			stop(err)
		}
	})
	if cause := context.Cause(lctx); cause != nil && ctx.Err() == nil {
		err = cause
	}
	if ctx.Err() != nil {
		return nil
	}
	return res.scrub(err)
}
