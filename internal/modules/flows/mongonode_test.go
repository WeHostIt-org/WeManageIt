package flows

import (
	"os"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func mongoResource(uri, db string) *fakeResources {
	return protoResources("mongodb", map[string]any{"connectionString": uri, "database": db})
}

func TestMongoDBNode(t *testing.T) {
	s := startFakeMongo(t)
	f := mongoResource("mongodb://"+s.addr+"/app?directConnection=true", "")
	run := func(params map[string]any, in ...Item) []Item {
		t.Helper()
		params["collection"] = "servers"
		out, _, err := runIntegration(t, f, "core.mongodb", params, "", in...)
		if err != nil {
			t.Fatalf("%v: %v", params["operation"], err)
		}
		return out[0]
	}
	// Insert writes each item, in batches, and gives the new IDs.
	out := run(map[string]any{"operation": "insert"},
		Item{JSON: map[string]any{"_id": "web1", "role": "web", "cores": 4.0}}, Item{JSON: map[string]any{"_id": "db1", "role": "db", "at": map[string]any{"$date": "2026-11-01T10:00:00Z"}}})
	if len(out) != 2 || out[0].JSON["insertedId"] != "web1" || out[1].PairedItem[0].Item != 1 || len(s.commands("insert")) != 1 {
		t.Fatalf("insert: %v %d", out, len(s.commands("insert")))
	}
	// Extended JSON in an item becomes BSON: a real date.
	if _, isDate := field(s.docs("app.servers")[1], "at").(bson.DateTime); !isDate {
		t.Fatalf("the date was stored as %T", field(s.docs("app.servers")[1], "at"))
	}
	run(map[string]any{"operation": "insert", "fields": []any{"role"}}, Item{JSON: map[string]any{"role": "cache", "secret": "x"}})
	if d := s.docs("app.servers")[2]; field(d, "secret") != nil || field(d, "role") != "cache" {
		t.Fatalf("chosen fields: %v", d)
	}
	// Find with an expression filter, fields, sort and limit; documents
	// come back as plain JSON.
	out = run(map[string]any{"operation": "find", "filter": `{"role": "{{ $json.role }}"}`, "projection": `{"cores": 1}`, "sort": `{"_id": -1}`, "limit": 5.0},
		Item{JSON: map[string]any{"role": "db"}})
	if len(out) != 1 || out[0].JSON["_id"] != "db1" || out[0].JSON["at"] != "2026-11-01T10:00:00Z" {
		t.Fatalf("find: %v", out)
	}
	find := s.commands("find")[0]
	if !sameValue(field(find, "projection"), bson.D{{Key: "cores", Value: int32(1)}}) || !sameValue(field(find, "sort"), bson.D{{Key: "_id", Value: int32(-1)}}) || field(find, "limit") != int64(5) {
		t.Fatalf("the find command: %v", find)
	}
	// The cache document's ObjectId is its hex.
	out = run(map[string]any{"operation": "find", "filter": `{"role": "cache"}`})
	if id, _ := out[0].JSON["_id"].(string); len(id) != 24 {
		t.Fatalf("an ObjectId: %v", out[0].JSON["_id"])
	}
	// Update one, and upsert.
	out = run(map[string]any{"operation": "update", "filter": `{"_id": "web1"}`, "update": `{"$set": {"cores": 8}}`})
	if out[0].JSON["matched"] != int64(1) || out[0].JSON["modified"] != int64(1) {
		t.Fatalf("update: %v", out)
	}
	out = run(map[string]any{"operation": "update", "filter": `{"_id": "new1"}`, "update": `{"$set": {"role": "web"}}`, "upsert": true})
	if out[0].JSON["upsertedId"] == nil {
		t.Fatalf("upsert: %v", out)
	}
	if u := field(s.commands("update")[0], "updates").(bson.A)[0].(bson.D); field(u, "multi") == true {
		t.Fatalf("update one sent multi: %v", u)
	}
	// Aggregate sends the pipeline and returns its documents.
	out = run(map[string]any{"operation": "aggregate", "pipeline": `[{"$match": {"role": "web"}}, {"$count": "n"}]`})
	if len(out) != 4 || len(field(s.commands("aggregate")[0], "pipeline").(bson.A)) != 2 {
		t.Fatalf("aggregate: %d items", len(out))
	}
	// Delete every matching document.
	out = run(map[string]any{"operation": "delete", "filter": `{"role": "web"}`, "many": true})
	if out[0].JSON["deleted"] != int64(2) || len(s.docs("app.servers")) != 2 {
		t.Fatalf("delete: %v, %d left", out, len(s.docs("app.servers")))
	}
	// A database parameter overrides the connection string's.
	run(map[string]any{"operation": "insert", "database": "other"}, Item{JSON: map[string]any{"a": 1.0}})
	if len(s.docs("other.servers")) != 1 {
		t.Fatal("the database parameter was not used")
	}
}

func TestMongoDBNodeErrors(t *testing.T) {
	for params, want := range map[string]string{
		`{"operation":"find"}`:                                  "name the collection",
		`{"operation":"delete","collection":"c"}`:               "Delete needs a filter",
		`{"operation":"update","collection":"c"}`:               "write the update",
		`{"operation":"aggregate","collection":"c"}`:            "write the pipeline",
		`{"operation":"find","collection":"c","filter":"{bad"}`: "filter is not valid Extended JSON",
		`{"operation":"find","collection":"c","limit":0}`:       "a limit is 1",
	} {
		if p := checkProblemsJSON(t, "core.mongodb", params); !strings.Contains(p, want) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
	// A refused connection names the server, never the password.
	f := mongoResource("mongodb://flows:mongo-secret-pw@127.0.0.1:1/app?directConnection=true&serverSelectionTimeoutMS=500", "")
	_, _, err := runIntegration(t, f, "core.mongodb", map[string]any{"operation": "find", "collection": "c", "timeout": 2.0}, "")
	if err == nil || strings.Contains(err.Error(), "mongo-secret-pw") {
		t.Fatalf("a refused connection: %v", err)
	}
	// No database anywhere.
	s := startFakeMongo(t)
	f = mongoResource("mongodb://"+s.addr+"/?directConnection=true", "")
	if _, _, err := runIntegration(t, f, "core.mongodb", map[string]any{"operation": "find", "collection": "c"}, ""); err == nil || !strings.Contains(err.Error(), "name the database") {
		t.Fatalf("no database: %v", err)
	}
	// A private address needs an administrator's resource.
	r := f.res["res"]
	r.AdminSaved = false
	f.res["res"] = r
	if _, _, err := runIntegration(t, f, "core.mongodb", map[string]any{"operation": "find", "collection": "c", "database": "d", "timeout": 3.0}, ""); err == nil || !strings.Contains(err.Error(), "private network address blocked") {
		t.Fatalf("a private address: %v", err)
	}
}

func TestBSONJSON(t *testing.T) {
	id := bson.NewObjectID()
	d := bson.D{{Key: "_id", Value: id}, {Key: "at", Value: bson.NewDateTimeFromTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))},
		{Key: "n", Value: int32(3)}, {Key: "tags", Value: bson.A{"a", bson.D{{Key: "x", Value: true}}}},
		{Key: "bin", Value: bson.Binary{Data: []byte{1, 2}}}, {Key: "ts", Value: bson.Timestamp{T: 5, I: 1}}}
	j := bsonJSON(d).(map[string]any)
	if j["_id"] != id.Hex() || j["at"] != "2026-01-02T03:04:05Z" || j["n"] != int32(3) || j["bin"] != "AQI=" ||
		j["tags"].([]any)[1].(map[string]any)["x"] != true || j["ts"].(map[string]any)["$timestamp"] == nil {
		t.Fatalf("bsonJSON: %v", j)
	}
	if !pipelineWrites(bson.A{bson.D{{Key: "$match", Value: bson.D{}}}, bson.D{{Key: "$out", Value: "x"}}}) || pipelineWrites(bson.A{bson.D{{Key: "$match", Value: bson.D{}}}}) {
		t.Fatal("pipelineWrites")
	}
}

// TestMongoDBLive runs the node against a real server when
// WMI_TEST_MONGODB_URI is set.
func TestMongoDBLive(t *testing.T) {
	uri := os.Getenv("WMI_TEST_MONGODB_URI")
	if uri == "" {
		t.Skip("no MongoDB server: set WMI_TEST_MONGODB_URI")
	}
	f := mongoResource(uri, "wmi_test")
	coll := "flows_" + time.Now().Format("150405.000000")
	if _, _, err := runIntegration(t, f, "core.mongodb", map[string]any{"operation": "insert", "collection": coll}, "", Item{JSON: map[string]any{"k": 1.0}}); err != nil {
		t.Fatal(err)
	}
	out, _, err := runIntegration(t, f, "core.mongodb", map[string]any{"operation": "find", "collection": coll, "filter": `{"k": 1}`}, "")
	if err != nil || len(out[0]) != 1 {
		t.Fatalf("find: %v %v", out, err)
	}
	if _, _, err := runIntegration(t, f, "core.mongodb", map[string]any{"operation": "delete", "collection": coll, "filter": `{"k": 1}`, "many": true}, ""); err != nil {
		t.Fatal(err)
	}
}
