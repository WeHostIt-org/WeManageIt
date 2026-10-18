package probe

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func pbStr(num int, s string) []byte { return pbAppendBytes(nil, num, []byte(s)) }

func pbVar(num int, v uint64) []byte { return pbAppendVarint(pbAppendTag(nil, num, pbVarint), v) }

func pbSub(num int, parts ...[]byte) []byte { return pbAppendBytes(nil, num, bytes.Join(parts, nil)) }

// pbFieldProto is a FieldDescriptorProto (label 1 optional, 3 repeated).
func pbFieldProto(name string, num, label, typ int, typeName string) []byte {
	b := bytes.Join([][]byte{pbStr(1, name), pbVar(3, uint64(num)), pbVar(4, uint64(label)), pbVar(5, uint64(typ))}, nil)
	if typeName != "" {
		b = append(b, pbStr(6, typeName)...)
	}
	return pbAppendBytes(nil, 2, b)
}

// echoFiles are the descriptors of the fake echo service: echo.proto and
// the timestamp.proto it imports.
func echoFiles() (echo, timestamp []byte) {
	timestamp = bytes.Join([][]byte{
		pbStr(1, "google/protobuf/timestamp.proto"), pbStr(2, "google.protobuf"),
		pbSub(4, pbStr(1, "Timestamp"), pbFieldProto("seconds", 1, 1, pbTInt64, ""), pbFieldProto("nanos", 2, 1, pbTInt32, "")),
	}, nil)
	labelsEntry := pbSub(3, pbStr(1, "LabelsEntry"),
		pbFieldProto("key", 1, 1, pbTString, ""), pbFieldProto("value", 2, 1, pbTString, ""),
		pbSub(7, pbVar(7, 1)))
	req := pbSub(4, pbStr(1, "EchoRequest"),
		pbFieldProto("message", 1, 1, pbTString, ""),
		pbFieldProto("count", 2, 1, pbTInt32, ""),
		pbFieldProto("tags", 3, 3, pbTString, ""),
		pbFieldProto("inner", 4, 1, pbTMessage, ".echo.Inner"),
		pbFieldProto("level", 5, 1, pbTEnum, ".echo.Level"),
		pbFieldProto("big_number", 6, 1, pbTInt64, ""),
		pbFieldProto("labels", 7, 3, pbTMessage, ".echo.EchoRequest.LabelsEntry"),
		pbFieldProto("ratio", 8, 1, pbTDouble, ""),
		pbFieldProto("when", 9, 1, pbTMessage, ".google.protobuf.Timestamp"),
		pbFieldProto("scores", 10, 3, pbTSint32, ""),
		labelsEntry)
	inner := pbSub(4, pbStr(1, "Inner"), pbFieldProto("flag", 1, 1, pbTBool, ""))
	level := pbSub(5, pbStr(1, "Level"), pbSub(2, pbStr(1, "LOW"), pbVar(2, 0)), pbSub(2, pbStr(1, "HIGH"), pbVar(2, 1)))
	svc := pbSub(6, pbStr(1, "Echo"), pbSub(2, pbStr(1, "Say"), pbStr(2, ".echo.EchoRequest"), pbStr(3, ".echo.EchoRequest")))
	echo = bytes.Join([][]byte{pbStr(1, "echo.proto"), pbStr(2, "echo"), pbStr(3, "google/protobuf/timestamp.proto"), req, inner, level, svc}, nil)
	return echo, timestamp
}

func grpcFrames(msgs ...[]byte) []byte {
	var b []byte
	for _, m := range msgs {
		b = append(b, 0)
		b = binary.BigEndian.AppendUint32(b, uint32(len(m)))
		b = append(b, m...)
	}
	return b
}

// fakeGRPC serves health, echo.Echo/Say (needs x-token metadata),
// plain.Raw/Echo (not in reflection) and v1alpha reflection.
func fakeGRPC(t *testing.T, useTLS bool) *httptest.Server {
	t.Helper()
	echoFD, tsFD := echoFiles()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.Header.Get("Content-Type") != "application/grpc" || r.Header.Get("Te") != "trailers" {
			http.Error(w, "not gRPC", http.StatusBadRequest)
			return
		}
		if r.Header.Get("Grpc-Timeout") == "" {
			http.Error(w, "no grpc-timeout", http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(r.Body)
		var msgs [][]byte
		for len(data) >= 5 {
			n := binary.BigEndian.Uint32(data[1:5])
			msgs = append(msgs, data[5:5+n])
			data = data[5+n:]
		}
		w.Header().Set("Content-Type", "application/grpc")
		status := func(code int, msg string) {
			w.Header().Set("Grpc-Status", strconv.Itoa(code))
			w.Header().Set("Grpc-Message", msg)
			w.WriteHeader(http.StatusOK)
		}
		reply := func(out ...[]byte) {
			w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
			w.WriteHeader(http.StatusOK)
			w.Write(grpcFrames(out...))
			w.Header().Set("Grpc-Status", "0")
		}
		switch r.URL.Path {
		case "/grpc.health.v1.Health/Check":
			var service string
			fields, _ := pbParse(msgs[0])
			for _, f := range fields {
				if f.num == 1 {
					service = string(f.b)
				}
			}
			switch service {
			case "", "echo.Echo":
				reply(pbVar(1, 1))
			case "down":
				reply(pbVar(1, 2))
			default:
				status(5, "unknown service")
			}
		case "/echo.Echo/Say":
			if r.Header.Get("x-token") != "t0k" {
				status(16, "missing token")
				return
			}
			reply(msgs[0])
		case "/plain.Raw/Echo":
			reply(msgs[0])
		case "/grpc.reflection.v1alpha.ServerReflection/ServerReflectionInfo":
			var out [][]byte
			for _, m := range msgs {
				fields, _ := pbParse(m)
				for _, f := range fields {
					switch {
					case f.num == 4 && string(f.b) == "echo.Echo":
						out = append(out, pbSub(4, pbAppendBytes(nil, 1, echoFD)))
					case f.num == 3 && string(f.b) == "google/protobuf/timestamp.proto":
						out = append(out, pbSub(4, pbAppendBytes(nil, 1, tsFD)))
					case f.num == 3 || f.num == 4:
						out = append(out, pbSub(7, pbVar(1, 5), pbStr(2, "not found: "+string(f.b))))
					}
				}
			}
			reply(out...)
		default:
			status(12, "unknown method "+r.URL.Path)
		}
	})
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	if useTLS {
		srv.EnableHTTP2 = true
		srv.StartTLS()
	} else {
		srv.Config.Protocols = new(http.Protocols)
		srv.Config.Protocols.SetUnencryptedHTTP2(true)
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv
}

func TestGRPC(t *testing.T) {
	srv := fakeGRPC(t, false)
	addr := strings.TrimPrefix(srv.URL, "http://")
	token := map[string]string{"X-Token": "t0k"}
	raw := base64.StdEncoding.EncodeToString(pbStr(1, "raw-hello"))
	cases := []struct {
		name     string
		g        GRPC
		keyword  string
		invert   bool
		up       bool
		msg      string
		response string
	}{
		{name: "health overall", g: GRPC{}, up: true, msg: "SERVING"},
		{name: "health service", g: GRPC{ServiceName: "echo.Echo", Mode: "health"}, up: true, msg: "SERVING"},
		{name: "health not serving", g: GRPC{ServiceName: "down"}, msg: "NOT_SERVING"},
		{name: "health unknown", g: GRPC{ServiceName: "nope"}, msg: "gRPC status NOT_FOUND: unknown service"},
		{name: "unary json keyword", g: GRPC{ServiceName: "echo.Echo", Method: "Say", Metadata: token,
			Body: `{"message":"hello","count":3,"tags":["a","b"],"inner":{"flag":true},"level":"HIGH","bigNumber":"9000000000","labels":{"k":"v"},"ratio":0.5,"scores":[-2,5]}`},
			keyword: `"level":"HIGH"`, up: true, msg: `keyword "\"level\":\"HIGH\"" found`,
			response: `{"bigNumber":"9000000000","count":3,"inner":{"flag":true},"labels":{"k":"v"},"level":"HIGH","message":"hello","ratio":0.5,"scores":[-2,5],"tags":["a","b"]}`},
		{name: "unary original field names", g: GRPC{ServiceName: "echo.Echo", Method: "Say", Metadata: token, Body: `{"big_number":-7}`},
			up: true, response: `{"bigNumber":"-7"}`},
		{name: "unary keyword missing", g: GRPC{ServiceName: "echo.Echo", Method: "Say", Metadata: token, Body: `{"message":"hello"}`},
			keyword: "bye", msg: `keyword "bye" not found in {"message":"hello"}`},
		{name: "unary keyword inverted", g: GRPC{ServiceName: "echo.Echo", Method: "Say", Metadata: token, Body: `{"message":"hello"}`},
			keyword: "bye", invert: true, up: true, msg: `keyword "bye" not found`},
		{name: "metadata missing", g: GRPC{ServiceName: "echo.Echo", Method: "Say", Body: `{}`}, msg: "gRPC status UNAUTHENTICATED: missing token"},
		{name: "unknown field", g: GRPC{ServiceName: "echo.Echo", Method: "Say", Metadata: token, Body: `{"nope":1}`}, msg: `body: echo.EchoRequest has no field "nope"`},
		{name: "wrong type", g: GRPC{ServiceName: "echo.Echo", Method: "Say", Metadata: token, Body: `{"count":"x"}`}, msg: `body: field "count": "x" is not a 32-bit integer`},
		{name: "unsupported well-known type", g: GRPC{ServiceName: "echo.Echo", Method: "Say", Metadata: token, Body: `{"when":"2024-01-01T00:00:00Z"}`},
			msg: "google.protobuf.Timestamp fields are not supported in JSON bodies"},
		{name: "raw body without reflection", g: GRPC{ServiceName: "plain.Raw", Method: "Echo", Body: "base64:" + raw},
			keyword: "7261772d68656c6c6f", up: true, response: "0a097261772d68656c6c6f"},
		{name: "json body without reflection", g: GRPC{ServiceName: "plain.Raw", Method: "Echo", Body: `{"a":1}`},
			msg: "needs server reflection: gRPC status NOT_FOUND: not found: plain.Raw"},
		{name: "unknown method", g: GRPC{ServiceName: "plain.Raw", Method: "Nope", Body: "base64:"}, msg: "gRPC status UNIMPLEMENTED: unknown method /plain.Raw/Nope"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := c.g
			g.URL = addr
			s := &Spec{Type: "grpc-keyword", GRPC: &g, Keyword: c.keyword, InvertKeyword: c.invert, TimeoutMs: 5000}
			if err := Validate(s); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			r := Run(context.Background(), s, nil)
			if r.Up != c.up || !strings.Contains(r.Message, c.msg) {
				t.Fatalf("got up=%v %q, want up=%v containing %q", r.Up, r.Message, c.up, c.msg)
			}
			if c.response != "" && string(r.Response) != c.response {
				t.Fatalf("response %s, want %s", r.Response, c.response)
			}
		})
	}
}

func TestGRPCTLS(t *testing.T) {
	srv := fakeGRPC(t, true)
	s := &Spec{Type: "grpc-keyword", GRPC: &GRPC{URL: strings.TrimPrefix(srv.URL, "https://"), TLS: true}, IgnoreTLS: true, TimeoutMs: 5000}
	r := Run(context.Background(), s, nil)
	if !r.Up || r.Message != "SERVING" {
		t.Fatalf("got up=%v %q, want SERVING", r.Up, r.Message)
	}
	if r.Cert == nil || r.Cert.Valid {
		t.Fatalf("cert %+v, want the test server's (unverified) certificate", r.Cert)
	}
	s.IgnoreTLS = false
	if r := Run(context.Background(), s, nil); r.Up || !strings.Contains(r.Message, "certificate") {
		t.Fatalf("verified TLS: got up=%v %q, want a certificate error", r.Up, r.Message)
	}
}

func TestGRPCTimeout(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	defer srv.Close()
	s := &Spec{Type: "grpc-keyword", GRPC: &GRPC{URL: strings.TrimPrefix(srv.URL, "http://")}, TimeoutMs: 300}
	start := time.Now()
	r := Run(context.Background(), s, nil)
	if r.Up || !strings.Contains(r.Message, "timed out") || time.Since(start) > 3*time.Second {
		t.Fatalf("got up=%v %q after %s, want a timeout", r.Up, r.Message, time.Since(start))
	}
}

func TestGRPCValidate(t *testing.T) {
	cases := []struct {
		g   *GRPC
		err string
	}{
		{nil, "gRPC URL is required"},
		{&GRPC{}, "gRPC URL is required"},
		{&GRPC{URL: "host:99999"}, "is not host:port"},
		{&GRPC{URL: "ftp://host:1"}, "not supported"},
		{&GRPC{URL: "host:50051", Mode: "stream"}, "mode must be one of"},
		{&GRPC{URL: "host:50051", Mode: "unary"}, "service name is required"},
		{&GRPC{URL: "host:50051", ServiceName: "a.B", Method: "C", Body: "base64:!!"}, "not base64"},
		{&GRPC{URL: "host:50051", ServiceName: "a.B", Method: "C", Body: "[1]"}, "JSON object"},
		{&GRPC{URL: "grpcs://host", ServiceName: "a.B", Method: "C", Body: `{"x":1}`}, ""},
		{&GRPC{URL: "host:50051"}, ""},
	}
	for _, c := range cases {
		err := Validate(&Spec{Type: "grpc-keyword", GRPC: c.g})
		if (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("Validate(%+v) = %v, want %q", c.g, err, c.err)
		}
	}
}
