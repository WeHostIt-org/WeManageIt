package flows

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/connstring"
)

// The MongoDB node finds, inserts, updates and deletes documents of a
// collection and runs aggregation pipelines, on a mongodb Connection
// Resource, with the official driver. Filters, updates and pipelines are
// Extended JSON, so {"$oid": …} and {"$date": …} give ObjectIds and dates;
// documents come back as plain JSON.

func init() {
	registerNode(mongoNode{})
	protocolTypes["core.mongodb"] = true
}

var mongoOperations = []string{"find", "insert", "update", "delete", "aggregate"}

const (
	defaultMongoTimeout = 30
	maxMongoTimeout     = 300
	defaultMongoLimit   = 100
	mongoBatch          = 100
)

type mongoNode struct{}

func (mongoNode) Spec() NodeSpec {
	filtered := show("operation", []string{"find", "update", "delete"})
	return NodeSpec{Type: "core.mongodb", Version: 1, Title: "MongoDB", Group: "core", Mode: "once", Icon: "database", Docs: "flow-nodes/mongodb.md",
		Description: "Finds, inserts, updates and deletes documents in a MongoDB collection, and runs aggregation pipelines. Documents become items.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "MongoDB", Types: []string{"mongodb"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: mongoOperations, Default: "find", Required: true, Choices: []Choice{
				{Value: "find", Label: "Find"}, {Value: "insert", Label: "Insert"}, {Value: "update", Label: "Update"},
				{Value: "delete", Label: "Delete"}, {Value: "aggregate", Label: "Aggregate"}}},
			{Name: "database", Label: "Database", Type: "string", Description: "Empty uses the resource's database, or the connection string's."},
			{Name: "collection", Label: "Collection", Type: "string", Required: true},
			{Name: "filter", Label: "Filter", Type: "code", ShowWhen: filtered,
				Description: `Extended JSON, such as {"status": "open", "_id": {"$oid": "{{ $json.id }}"}}. Empty matches every document, except for Delete.`},
			{Name: "projection", Label: "Fields", Type: "code", ShowWhen: show("operation", "find"), Description: `Extended JSON, such as {"name": 1, "_id": 0}.`},
			{Name: "sort", Label: "Sort", Type: "code", ShowWhen: show("operation", "find"), Description: `Extended JSON, such as {"created": -1}.`},
			{Name: "skip", Label: "Skip", Type: "number", ShowWhen: show("operation", "find")},
			{Name: "limit", Label: "Limit", Type: "number", Default: defaultMongoLimit, ShowWhen: show("operation", "find"), Description: "Up to 10,000 documents for each item."},
			{Name: "fields", Label: "Fields to insert", Type: "fieldList", ShowWhen: show("operation", "insert"), Description: "Empty inserts every field of the item."},
			{Name: "update", Label: "Update", Type: "code", ShowWhen: show("operation", "update"),
				Description: `Extended JSON with update operators, such as {"$set": {"status": "{{ $json.status }}"}}, or a pipeline.`},
			{Name: "many", Label: "Every matching document", Type: "boolean", ShowWhen: show("operation", []string{"update", "delete"}),
				Description: "Off changes only the first document the filter matches."},
			{Name: "upsert", Label: "Insert when nothing matches", Type: "boolean", ShowWhen: show("operation", "update")},
			{Name: "pipeline", Label: "Pipeline", Type: "code", ShowWhen: show("operation", "aggregate"),
				Description: `Extended JSON: a list of stages, such as [{"$match": {"status": "open"}}, {"$group": {"_id": "$team", "n": {"$sum": 1}}}].`},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultMongoTimeout, Description: "For the whole node run, up to 300.", Advanced: true},
		}}
}

func (mongoNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (mongoNode) Check(n *Node, problem func(string, ...any)) {
	op := optionOr(n, "operation", "find")
	checkOption(n, "operation", mongoOperations, problem)
	if credentialRef(n, "credential") == "" {
		problem("choose the MongoDB database")
	}
	if strings.TrimSpace(paramString(n, "collection")) == "" {
		problem("name the collection")
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxMongoTimeout) {
		problem("a timeout is 1 to %d seconds", maxMongoTimeout)
	}
	if l, ok := n.Parameters["limit"].(float64); ok && (l < 1 || l > maxNodeItems) {
		problem("a limit is 1 to %d", maxNodeItems)
	}
	// JSON parameters without expressions must be valid now.
	for _, k := range []string{"filter", "projection", "sort", "update", "pipeline"} {
		s := strings.TrimSpace(paramString(n, k))
		if s == "" || strings.Contains(s, "{{") {
			continue
		}
		var v any
		if err := bson.UnmarshalExtJSON([]byte(s), false, &v); err != nil {
			problem("%s is not valid Extended JSON: %v", k, err)
		}
	}
	switch op {
	case "update":
		if strings.TrimSpace(paramString(n, "update")) == "" {
			problem("write the update")
		}
	case "delete":
		if strings.TrimSpace(paramString(n, "filter")) == "" {
			problem("Delete needs a filter")
		}
	case "aggregate":
		if strings.TrimSpace(paramString(n, "pipeline")) == "" {
			problem("write the pipeline")
		}
	}
}

// mongoClient connects to the node's mongodb resource.
func (c *NodeCall) mongoClient(ctx context.Context, timeout time.Duration) (*mongo.Client, string, *protoRes, error) {
	p, err := c.openProto(ctx, "mongodb")
	if err != nil {
		return nil, "", nil, err
	}
	uri := p.text("connectionString")
	cs, err := connstring.ParseAndValidate(uri)
	if err != nil {
		return nil, "", p, p.scrub(fmt.Errorf("resource %s: the connection string is not valid: %w", p.Name, err))
	}
	if cs.Password != "" {
		p.secrets = append(p.secrets, cs.Password)
		c.r.addSecret(cs.Password)
	}
	// Private networks are allowed when an administrator saved the
	// resource, or every host is one of the Flow settings' private hosts.
	private := p.AdminSaved
	if !private {
		allowed := c.r.m.settings(ctx).PrivateHosts
		private = len(cs.Hosts) > 0
		for _, h := range cs.Hosts {
			host, _, err := net.SplitHostPort(h)
			if err != nil {
				host = h
			}
			if !slices.Contains(allowed, strings.ToLower(host)) {
				private = false
			}
		}
	}
	d := c.r.egressDialer(ctx, "", private, min(timeout, 30*time.Second))
	opts := options.Client().ApplyURI(uri).SetDialer(d).SetAppName("WeManageIt Flows").
		SetServerSelectionTimeout(min(timeout, 30*time.Second)).SetConnectTimeout(min(timeout, 30*time.Second))
	if testRoots != nil && opts.TLSConfig != nil {
		opts.TLSConfig.RootCAs = testRoots
	}
	cl, err := mongo.Connect(opts)
	if err != nil {
		return nil, "", p, p.scrub(fmt.Errorf("could not connect to %s: %w", p.Name, err))
	}
	db := cmpOr(p.text("database"), cs.Database)
	return cl, db, p, nil
}

func (mongoNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	n := c.Node
	op := optionOr(n, "operation", "find")
	if !slices.Contains(mongoOperations, op) {
		return nil, fmt.Errorf("unknown operation %q", op)
	}
	timeout := timeoutParam(n, defaultMongoTimeout, maxMongoTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cl, db, res, err := c.mongoClient(ctx, timeout)
	if err != nil {
		return nil, err
	}
	defer cl.Disconnect(context.WithoutCancel(ctx))
	m := &mongoRun{c: c, cl: cl, db: db}
	out, err := m.run(ctx, op)
	err = res.scrub(err)
	if m.write {
		c.r.changed(ctx, c, "mongodb."+op, res.ID, err, map[string]any{"resource": res.Name, "collection": m.collection,
			"inserted": m.inserted, "matched": m.matched, "modified": m.modified, "deleted": m.deleted, "upserted": m.upserted})
	}
	if err != nil {
		return nil, err
	}
	c.Logf("%s on %s: %d item(s)", op, res.Name, len(out))
	return one(out), nil
}

// mongoRun is one node run's operation and what it changed.
type mongoRun struct {
	c                                              *NodeCall
	cl                                             *mongo.Client
	db, collection                                 string
	write                                          bool
	inserted, matched, modified, deleted, upserted int64
}

func (m *mongoRun) run(ctx context.Context, op string) ([]Item, error) {
	in := m.c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	out := []Item{}
	bytes := 0
	add := func(i int, j map[string]any) error {
		out = append(out, Item{JSON: j, PairedItem: []Pair{{Item: i}}})
		b, _ := json.Marshal(j)
		bytes += len(b)
		switch {
		case len(out) > maxNodeItems:
			return fmt.Errorf("the node would output more than %d items", maxNodeItems)
		case bytes > maxDBBytes:
			return fmt.Errorf("the documents passed %d MiB; choose fewer fields or documents", maxDBBytes>>20)
		}
		return nil
	}
	var batch []any
	var batchFrom []int
	var coll *mongo.Collection
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		m.write = true
		res, err := coll.InsertMany(ctx, batch)
		if res != nil {
			m.inserted += int64(len(res.InsertedIDs))
		}
		if err != nil {
			return err
		}
		for k, id := range res.InsertedIDs {
			if err := add(batchFrom[k], map[string]any{"insertedId": bsonJSON(id)}); err != nil {
				return err
			}
		}
		batch, batchFrom = nil, nil
		return nil
	}
	for i, it := range in {
		p, err := m.c.ParamsFor(i)
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		name := strings.TrimSpace(str(p["collection"]))
		if name == "" {
			return nil, itemError(len(in), i, errors.New("name the collection"))
		}
		db := cmpOr(strings.TrimSpace(str(p["database"])), m.db)
		if db == "" {
			return nil, errors.New("name the database: the resource and its connection string give none")
		}
		if coll != nil && (coll.Name() != name || coll.Database().Name() != db) {
			if err := flush(); err != nil {
				return nil, itemError(len(in), i, err)
			}
		}
		coll, m.collection = m.cl.Database(db).Collection(name), name
		filter, err := extJSON(p["filter"], "filter", bson.D{})
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		switch op {
		case "find":
			fo := options.Find().SetLimit(int64(min(max(intParam(p, "limit", defaultMongoLimit), 1), maxNodeItems)))
			if s := intParam(p, "skip", 0); s > 0 {
				fo.SetSkip(int64(s))
			}
			if v, err := extJSON(p["projection"], "fields", nil); err != nil {
				return nil, itemError(len(in), i, err)
			} else if v != nil {
				fo.SetProjection(v)
			}
			if v, err := extJSON(p["sort"], "sort", nil); err != nil {
				return nil, itemError(len(in), i, err)
			} else if v != nil {
				fo.SetSort(v)
			}
			cur, err := coll.Find(ctx, filter, fo)
			if err != nil {
				return nil, itemError(len(in), i, err)
			}
			if err := m.drain(ctx, cur, i, add); err != nil {
				return nil, itemError(len(in), i, err)
			}
		case "insert":
			doc := it.JSON
			if fields := stringList(p["fields"]); len(fields) > 0 {
				doc = pick(it.JSON, fields, true)
			}
			b, err := json.Marshal(doc)
			if err != nil {
				return nil, itemError(len(in), i, err)
			}
			var d bson.D
			if err := bson.UnmarshalExtJSON(b, false, &d); err != nil {
				return nil, itemError(len(in), i, fmt.Errorf("the item is not a document: %w", err))
			}
			batch, batchFrom = append(batch, d), append(batchFrom, i)
			if len(batch) >= mongoBatch {
				if err := flush(); err != nil {
					return nil, itemError(len(in), i, err)
				}
			}
		case "update":
			upd, err := extJSON(p["update"], "update", nil)
			if err != nil || upd == nil {
				return nil, itemError(len(in), i, cmpErr(err, errors.New("write the update")))
			}
			uo := options.UpdateMany().SetUpsert(p["upsert"] == true)
			var res *mongo.UpdateResult
			m.write = true
			if p["many"] == true {
				res, err = coll.UpdateMany(ctx, filter, upd, uo)
			} else {
				res, err = coll.UpdateOne(ctx, filter, upd, options.UpdateOne().SetUpsert(p["upsert"] == true))
			}
			if err != nil {
				return nil, itemError(len(in), i, err)
			}
			m.matched, m.modified, m.upserted = m.matched+res.MatchedCount, m.modified+res.ModifiedCount, m.upserted+res.UpsertedCount
			j := map[string]any{"matched": res.MatchedCount, "modified": res.ModifiedCount}
			if res.UpsertedID != nil {
				j["upsertedId"] = bsonJSON(res.UpsertedID)
			}
			if err := add(i, j); err != nil {
				return nil, err
			}
		case "delete":
			if d, ok := filter.(bson.D); ok && len(d) == 0 {
				return nil, itemError(len(in), i, errors.New("Delete needs a filter"))
			}
			var res *mongo.DeleteResult
			m.write = true
			if p["many"] == true {
				res, err = coll.DeleteMany(ctx, filter)
			} else {
				res, err = coll.DeleteOne(ctx, filter)
			}
			if err != nil {
				return nil, itemError(len(in), i, err)
			}
			m.deleted += res.DeletedCount
			if err := add(i, map[string]any{"deleted": res.DeletedCount}); err != nil {
				return nil, err
			}
		case "aggregate":
			pipe, err := extJSON(p["pipeline"], "pipeline", nil)
			if err != nil || pipe == nil {
				return nil, itemError(len(in), i, cmpErr(err, errors.New("write the pipeline")))
			}
			stages, ok := pipe.(bson.A)
			if !ok {
				return nil, itemError(len(in), i, errors.New("the pipeline is a list of stages"))
			}
			if pipelineWrites(stages) {
				m.write = true
			}
			cur, err := coll.Aggregate(ctx, stages)
			if err != nil {
				return nil, itemError(len(in), i, err)
			}
			if err := m.drain(ctx, cur, i, add); err != nil {
				return nil, itemError(len(in), i, err)
			}
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return out, nil
}

// drain turns a cursor's documents into items, up to the item limit.
func (m *mongoRun) drain(ctx context.Context, cur *mongo.Cursor, i int, add func(int, map[string]any) error) error {
	defer cur.Close(context.WithoutCancel(ctx))
	for cur.Next(ctx) {
		var d bson.D
		if err := cur.Decode(&d); err != nil {
			return err
		}
		j, _ := bsonJSON(d).(map[string]any)
		if err := add(i, j); err != nil {
			return err
		}
	}
	return cur.Err()
}

// pipelineWrites reports whether a pipeline ends in $out or $merge.
func pipelineWrites(stages bson.A) bool {
	for _, s := range stages {
		if d, ok := s.(bson.D); ok {
			for _, e := range d {
				if e.Key == "$out" || e.Key == "$merge" {
					return true
				}
			}
		}
	}
	return false
}

func cmpErr(err, def error) error {
	if err != nil {
		return err
	}
	return def
}

// extJSON reads a JSON parameter as Extended JSON: text, or an object or
// list an expression gave. Empty is def.
func extJSON(v any, name string, def any) (any, error) {
	var b []byte
	switch x := v.(type) {
	case nil:
		return def, nil
	case string:
		if strings.TrimSpace(x) == "" {
			return def, nil
		}
		b = []byte(x)
	default:
		var err error
		if b, err = json.Marshal(x); err != nil {
			return nil, err
		}
	}
	// Decode through a wrapper, so a document stays ordered (bson.D) and
	// a list becomes bson.A.
	var w struct {
		V any `bson:"v"`
	}
	wrapped := append(append([]byte(`{"v":`), b...), '}')
	if err := bson.UnmarshalExtJSON(wrapped, false, &w); err != nil {
		return nil, fmt.Errorf("%s is not valid Extended JSON: %w", name, err)
	}
	return w.V, nil
}

// bsonJSON turns a BSON value into plain JSON: ObjectIds as their hex,
// dates in ISO form, decimals as text, binary data as base64, and other
// special types in their Extended JSON form.
func bsonJSON(v any) any {
	switch x := v.(type) {
	case nil, bool, string, int32, int64, float64:
		if f, ok := x.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
			return fmt.Sprint(f)
		}
		return x
	case bson.D:
		out := make(map[string]any, len(x))
		for _, e := range x {
			out[e.Key] = bsonJSON(e.Value)
		}
		return out
	case bson.M:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = bsonJSON(e)
		}
		return out
	case bson.A:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = bsonJSON(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = bsonJSON(e)
		}
		return out
	case bson.ObjectID:
		return x.Hex()
	case bson.DateTime:
		return x.Time().UTC().Format(time.RFC3339Nano)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case bson.Decimal128:
		return x.String()
	case bson.Binary:
		return base64.StdEncoding.EncodeToString(x.Data)
	case bson.Null, bson.Undefined:
		return nil
	}
	// Timestamps, regular expressions, codes and the like.
	if b, err := bson.MarshalExtJSON(bson.D{{Key: "v", Value: v}}, false, false); err == nil {
		var w map[string]any
		if json.Unmarshal(b, &w) == nil {
			return w["v"]
		}
	}
	return fmt.Sprint(v)
}
