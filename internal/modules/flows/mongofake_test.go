package flows

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// fakeMongo is a MongoDB server for tests, over OP_MSG (and OP_QUERY for
// the first handshake): hello, ping and endSessions, and find, insert,
// update ($set), delete and aggregate on in-memory collections, matching
// filters by top-level equality. It records every other command.
type fakeMongo struct {
	addr string
	mu   sync.Mutex
	data map[string][]bson.D
	cmds []bson.D
}

func startFakeMongo(t *testing.T) *fakeMongo {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeMongo{addr: ln.Addr().String(), data: map[string][]bson.D{}}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f
}

// commands are the recorded commands named name.
func (f *fakeMongo) commands(name string) []bson.D {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []bson.D
	for _, c := range f.cmds {
		if len(c) > 0 && c[0].Key == name {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeMongo) docs(ns string) []bson.D {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bson.D(nil), f.data[ns]...)
}

func field(d bson.D, k string) any {
	for _, e := range d {
		if e.Key == k {
			return e.Value
		}
	}
	return nil
}

func sameValue(a, b any) bool {
	x, _ := bson.MarshalExtJSON(bson.D{{Key: "v", Value: a}}, true, false)
	y, _ := bson.MarshalExtJSON(bson.D{{Key: "v", Value: b}}, true, false)
	return bytes.Equal(x, y)
}

func matches(doc, filter bson.D) bool {
	for _, e := range filter {
		if !sameValue(field(doc, e.Key), e.Value) {
			return false
		}
	}
	return true
}

func ok(extra ...bson.E) bson.D { return append(bson.D(extra), bson.E{Key: "ok", Value: 1.0}) }

func cursor(ns string, docs []bson.D) bson.D {
	batch := bson.A{}
	for _, d := range docs {
		batch = append(batch, d)
	}
	return ok(bson.E{Key: "cursor", Value: bson.D{{Key: "firstBatch", Value: batch}, {Key: "id", Value: int64(0)}, {Key: "ns", Value: ns}}})
}

func (f *fakeMongo) reply(cmd bson.D) bson.D {
	if len(cmd) == 0 {
		return bson.D{{Key: "ok", Value: 0.0}}
	}
	name := cmd[0].Key
	switch name {
	case "hello", "isMaster", "ismaster":
		return ok(bson.E{Key: "isWritablePrimary", Value: true}, bson.E{Key: "ismaster", Value: true}, bson.E{Key: "helloOk", Value: true},
			bson.E{Key: "maxBsonObjectSize", Value: int32(16777216)}, bson.E{Key: "maxMessageSizeBytes", Value: int32(48000000)},
			bson.E{Key: "maxWriteBatchSize", Value: int32(100000)}, bson.E{Key: "localTime", Value: bson.DateTime(time.Now().UnixMilli())},
			bson.E{Key: "logicalSessionTimeoutMinutes", Value: int32(30)}, bson.E{Key: "connectionId", Value: int32(1)},
			bson.E{Key: "minWireVersion", Value: int32(0)}, bson.E{Key: "maxWireVersion", Value: int32(21)}, bson.E{Key: "readOnly", Value: false})
	case "ping", "endSessions":
		return ok()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	coll, _ := cmd[0].Value.(string)
	db, _ := field(cmd, "$db").(string)
	ns := db + "." + coll
	switch name {
	case "insert":
		docs, _ := field(cmd, "documents").(bson.A)
		for _, d := range docs {
			f.data[ns] = append(f.data[ns], d.(bson.D))
		}
		return ok(bson.E{Key: "n", Value: int32(len(docs))})
	case "find":
		filter, _ := field(cmd, "filter").(bson.D)
		limit, _ := field(cmd, "limit").(int64)
		var out []bson.D
		for _, d := range f.data[ns] {
			if matches(d, filter) && (limit == 0 || int64(len(out)) < limit) {
				out = append(out, d)
			}
		}
		return cursor(ns, out)
	case "aggregate":
		return cursor(ns, f.data[ns])
	case "update":
		n, mod := 0, 0
		var upserted bson.A
		for k, u := range field(cmd, "updates").(bson.A) {
			u := u.(bson.D)
			q, _ := field(u, "q").(bson.D)
			set, _ := field(field(u, "u").(bson.D), "$set").(bson.D)
			multi, _ := field(u, "multi").(bool)
			hit := false
			for i, d := range f.data[ns] {
				if !matches(d, q) {
					continue
				}
				hit = true
				n++
				for _, s := range set {
					found := false
					for j := range d {
						if d[j].Key == s.Key {
							d[j].Value, found = s.Value, true
						}
					}
					if !found {
						d = append(d, s)
					}
				}
				f.data[ns][i] = d
				mod++
				if !multi {
					break
				}
			}
			if !hit && field(u, "upsert") == true {
				id := bson.NewObjectID()
				f.data[ns] = append(f.data[ns], append(bson.D{{Key: "_id", Value: id}}, append(q, set...)...))
				upserted = append(upserted, bson.D{{Key: "index", Value: int32(k)}, {Key: "_id", Value: id}})
			}
		}
		r := ok(bson.E{Key: "n", Value: int32(n + len(upserted))}, bson.E{Key: "nModified", Value: int32(mod)})
		if len(upserted) > 0 {
			r = append(bson.D{{Key: "upserted", Value: upserted}}, r...)
		}
		return r
	case "delete":
		n := 0
		for _, del := range field(cmd, "deletes").(bson.A) {
			del := del.(bson.D)
			q, _ := field(del, "q").(bson.D)
			limit, _ := field(del, "limit").(int32)
			kept := []bson.D{}
			for _, d := range f.data[ns] {
				if matches(d, q) && (limit == 0 || n < int(limit)) {
					n++
					continue
				}
				kept = append(kept, d)
			}
			f.data[ns] = kept
		}
		return ok(bson.E{Key: "n", Value: int32(n)})
	}
	return bson.D{{Key: "ok", Value: 0.0}, {Key: "errmsg", Value: "no such command: '" + name + "'"}, {Key: "code", Value: int32(59)}, {Key: "codeName", Value: "CommandNotFound"}}
}

// opMsg reads an OP_MSG body: its command, with document sequences added
// as lists under their names.
func opMsg(body []byte) bson.D {
	var cmd bson.D
	rest := body[4:]
	for len(rest) > 0 {
		kind := rest[0]
		rest = rest[1:]
		size := int(binary.LittleEndian.Uint32(rest))
		switch kind {
		case 0:
			_ = bson.Unmarshal(rest[:size], &cmd)
		case 1:
			seq := rest[4:size]
			end := bytes.IndexByte(seq, 0)
			name := string(seq[:end])
			seq = seq[end+1:]
			var docs bson.A
			for len(seq) > 0 {
				n := int(binary.LittleEndian.Uint32(seq))
				var d bson.D
				_ = bson.Unmarshal(seq[:n], &d)
				docs = append(docs, d)
				seq = seq[n:]
			}
			cmd = append(cmd, bson.E{Key: name, Value: docs})
		}
		rest = rest[size:]
	}
	return cmd
}

func (f *fakeMongo) serve(conn net.Conn) {
	defer conn.Close()
	for {
		var hdr [16]byte
		if _, err := io.ReadFull(conn, hdr[:]); err != nil {
			return
		}
		size := binary.LittleEndian.Uint32(hdr[0:])
		reqID := binary.LittleEndian.Uint32(hdr[4:])
		op := binary.LittleEndian.Uint32(hdr[12:])
		body := make([]byte, size-16)
		if _, err := io.ReadFull(conn, body); err != nil {
			return
		}
		var reply []byte
		switch op {
		case 2004: // OP_QUERY: flags, collection, skip, return, query
			name := bytes.IndexByte(body[4:], 0) + 4 + 1
			var cmd bson.D
			_ = bson.Unmarshal(body[name+8:], &cmd)
			doc, _ := bson.Marshal(f.reply(cmd))
			reply = binary.LittleEndian.AppendUint32(nil, 0)
			reply = binary.LittleEndian.AppendUint64(reply, 0)
			reply = binary.LittleEndian.AppendUint32(reply, 0)
			reply = binary.LittleEndian.AppendUint32(reply, 1)
			reply = append(reply, doc...)
			op = 1
		case 2013: // OP_MSG
			doc, _ := bson.Marshal(f.reply(opMsg(body)))
			reply = append(binary.LittleEndian.AppendUint32(nil, 0), 0)
			reply = append(reply, doc...)
		default:
			return
		}
		out := binary.LittleEndian.AppendUint32(nil, uint32(16+len(reply)))
		out = binary.LittleEndian.AppendUint32(out, reqID+1000)
		out = binary.LittleEndian.AppendUint32(out, reqID)
		out = binary.LittleEndian.AppendUint32(out, op)
		if _, err := conn.Write(append(out, reply...)); err != nil {
			return
		}
	}
}
