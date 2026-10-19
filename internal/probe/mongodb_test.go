//go:build !probe_lean

package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// fakeMongo answers the handshake (OP_QUERY or OP_MSG), ping, buildInfo
// and endSessions; other commands fail with CommandNotFound.
func fakeMongo(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakeMongo(conn)
		}
	}()
	return ln.Addr().String()
}

func fakeMongoReply(cmd bson.Raw) bson.D {
	elems, _ := cmd.Elements()
	if len(elems) == 0 {
		return bson.D{{Key: "ok", Value: 0.0}}
	}
	switch name := elems[0].Key(); name {
	case "hello", "isMaster", "ismaster":
		return bson.D{{Key: "ismaster", Value: true}, {Key: "helloOk", Value: true},
			{Key: "maxBsonObjectSize", Value: int32(16777216)}, {Key: "maxMessageSizeBytes", Value: int32(48000000)},
			{Key: "maxWriteBatchSize", Value: int32(100000)}, {Key: "localTime", Value: bson.DateTime(time.Now().UnixMilli())},
			{Key: "logicalSessionTimeoutMinutes", Value: int32(30)}, {Key: "connectionId", Value: int32(1)},
			{Key: "minWireVersion", Value: int32(0)}, {Key: "maxWireVersion", Value: int32(21)},
			{Key: "readOnly", Value: false}, {Key: "ok", Value: 1.0}}
	case "ping", "endSessions":
		return bson.D{{Key: "ok", Value: 1.0}}
	case "buildInfo":
		return bson.D{{Key: "version", Value: "8.0.4"}, {Key: "versionArray", Value: bson.A{int32(8), int32(0), int32(4)}}, {Key: "ok", Value: 1.0}}
	default:
		return bson.D{{Key: "ok", Value: 0.0}, {Key: "errmsg", Value: "no such command: '" + name + "'"},
			{Key: "code", Value: int32(59)}, {Key: "codeName", Value: "CommandNotFound"}}
	}
}

func serveFakeMongo(conn net.Conn) {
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
		var cmd bson.Raw
		var reply []byte
		switch op {
		case 2004: // OP_QUERY: flags, collection, skip, return, query
			name := bytes.IndexByte(body[4:], 0) + 4 + 1
			cmd = bson.Raw(body[name+8:])
			doc, _ := bson.Marshal(fakeMongoReply(cmd))
			reply = binary.LittleEndian.AppendUint32(nil, 0)   // flags
			reply = binary.LittleEndian.AppendUint64(reply, 0) // cursor
			reply = binary.LittleEndian.AppendUint32(reply, 0) // starting from
			reply = binary.LittleEndian.AppendUint32(reply, 1) // returned
			reply = append(reply, doc...)
			op = 1
		case 2013: // OP_MSG: flags, kind-0 section
			cmd = bson.Raw(body[5:])
			doc, _ := bson.Marshal(fakeMongoReply(cmd))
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

func TestMongoDB(t *testing.T) {
	addr := fakeMongo(t)
	cases := []struct {
		name string
		s    Spec
		up   bool
		msg  string
	}{
		{"ping", Spec{}, true, "command succeeded"},
		{"command with query", Spec{DatabaseQuery: `{"buildInfo": 1}`, JSONQuery: "version", ExpectedValue: "8.0.4"}, true, `query returned "8.0.4", expected == "8.0.4"`},
		{"array element", Spec{DatabaseQuery: `{"buildInfo": 1}`, JSONQuery: "versionArray[0]", JSONOperator: ">=", ExpectedValue: "7"}, true, `query returned "8", expected >= "7"`},
		{"query mismatch", Spec{DatabaseQuery: `{"buildInfo": 1}`, JSONQuery: "version", JSONOperator: "starts_with", ExpectedValue: "7."}, false, `query returned "8.0.4", expected starts_with "7."`},
		{"missing field", Spec{DatabaseQuery: `{"buildInfo": 1}`, JSONQuery: "gitVersion", ExpectedValue: "x"}, false, `query returned nothing, expected == "x"`},
		{"unknown command", Spec{DatabaseQuery: `{"frobnicate": 1}`}, false, "no such command"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := c.s
			s.Type, s.DatabaseConnectionString, s.TimeoutMs = "mongodb", "mongodb://"+addr+"/app", 5000
			if err := Validate(&s); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			r := Run(context.Background(), &s, nil)
			if r.Up != c.up || !strings.Contains(r.Message, c.msg) {
				t.Fatalf("got up=%v %q, want up=%v containing %q", r.Up, r.Message, c.up, c.msg)
			}
		})
	}
}

func TestMongoDBRefusedHidesPassword(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	s := &Spec{Type: "mongodb", DatabaseConnectionString: "mongodb://admin:Hunter2pw@" + addr + "/?authSource=admin", TimeoutMs: 1000}
	r := Run(context.Background(), s, nil)
	if r.Up || r.Message == "" || strings.Contains(r.Message, "Hunter2pw") {
		t.Fatalf("got up=%v %q, want a failure without the password", r.Up, r.Message)
	}
}

func TestMongoDBValidate(t *testing.T) {
	for _, c := range []struct {
		cs, query, want string
	}{
		{"", "", "connection string is required"},
		{"http://x", "", "must start with mongodb://"},
		{"mongodb://h", "{ping", "not a JSON command document"},
		{"mongodb://h", "{}", "empty command document"},
		{"mongodb+srv://cluster.example.com/db", `{"ping":1}`, ""},
	} {
		err := Validate(&Spec{Type: "mongodb", DatabaseConnectionString: c.cs, DatabaseQuery: c.query})
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("Validate(%q, %q) = %v, want %q", c.cs, c.query, err, c.want)
		}
	}
}
