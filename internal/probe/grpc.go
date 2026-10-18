package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"
)

func init() {
	Register("grpc-keyword", checkGRPC)
	RegisterValidator("grpc-keyword", validateGRPC)
}

func validateGRPC(s *Spec) error {
	g := s.GRPC
	if g == nil {
		return errors.New("gRPC URL is required")
	}
	if err := need("gRPC URL", g.URL); err != nil {
		return err
	}
	if _, _, err := grpcTarget(g); err != nil {
		return err
	}
	if err := oneOf("mode", g.Mode, "health", "unary"); err != nil {
		return err
	}
	if grpcMode(g) == "unary" {
		if err := need("service name", g.ServiceName, "method", g.Method); err != nil {
			return err
		}
		if _, isRaw, err := grpcRawBody(g.Body); isRaw && err != nil {
			return err
		} else if !isRaw && strings.TrimSpace(g.Body) != "" {
			var v any
			if err := json.Unmarshal([]byte(g.Body), &v); err != nil {
				return errors.New("body must be protobuf JSON or base64:<protobuf>")
			}
			if _, isObj := v.(map[string]any); !isObj {
				return errors.New("body must be a JSON object")
			}
		}
	}
	return nil
}

func grpcMode(g *GRPC) string {
	if g.Mode != "" {
		return g.Mode
	}
	if g.Method == "" {
		return "health"
	}
	return "unary"
}

// grpcTarget is host:port and whether TLS is used; the URL may carry a
// grpc(s):// or http(s):// scheme.
func grpcTarget(g *GRPC) (string, bool, error) {
	raw := strings.TrimSpace(g.URL)
	useTLS := g.TLS
	if scheme, rest, found := strings.Cut(raw, "://"); found {
		switch strings.ToLower(scheme) {
		case "https", "grpcs":
			useTLS = true
		case "http", "grpc", "dns":
		default:
			return "", false, fmt.Errorf("gRPC URL scheme %q is not supported", scheme)
		}
		raw = strings.Trim(rest, "/")
	}
	raw, _, _ = strings.Cut(raw, "/")
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		host, port = strings.Trim(raw, "[]"), "80"
		if useTLS {
			port = "443"
		}
	}
	if p, err := strconv.Atoi(port); host == "" || err != nil || p < 1 || p > 65535 {
		return "", false, fmt.Errorf("gRPC URL %q is not host:port", g.URL)
	}
	return net.JoinHostPort(host, port), useTLS, nil
}

// grpcRawBody decodes a "base64:" body; isRaw says whether it is one.
func grpcRawBody(body string) (b []byte, isRaw bool, err error) {
	rest, found := strings.CutPrefix(strings.TrimSpace(body), "base64:")
	if !found {
		return nil, false, nil
	}
	b, err = base64.StdEncoding.DecodeString(strings.TrimSpace(rest))
	if err != nil {
		if b, err = base64.RawStdEncoding.DecodeString(strings.TrimSpace(rest)); err != nil {
			return nil, true, errors.New("body after base64: is not base64")
		}
	}
	return b, true, nil
}

func checkGRPC(ctx context.Context, s *Spec, env *Env) Result {
	g := s.GRPC
	if g == nil {
		return fail("no gRPC settings")
	}
	addr, useTLS, err := grpcTarget(g)
	if err != nil {
		return fail("%v", err)
	}
	c, err := newGRPCClient(s, env, addr, useTLS)
	if err != nil {
		return fail("%v", err)
	}
	defer c.close()
	var r Result
	if grpcMode(g) == "health" {
		r = c.health(ctx, g.ServiceName)
	} else {
		r = c.unary(ctx, g)
	}
	r.Cert = c.certificate()
	return r
}

type grpcClient struct {
	s      *Spec
	tr     *http2.Transport
	scheme string
	host   string

	mu   sync.Mutex
	cert *Cert
}

func newGRPCClient(s *Spec, env *Env, addr string, useTLS bool) (*grpcClient, error) {
	c := &grpcClient{s: s, host: addr, scheme: "http"}
	c.tr = &http2.Transport{AllowHTTP: !useTLS, DisableCompression: true}
	if !useTLS {
		c.tr.DialTLSContext = func(ctx context.Context, _, a string, _ *tls.Config) (net.Conn, error) {
			return env.dial(ctx, s.network("tcp"), a)
		}
		return c, nil
	}
	c.scheme = "https"
	name, _, _ := net.SplitHostPort(addr)
	cfg, err := s.tlsConfig(env, name)
	if err != nil {
		return nil, err
	}
	cfg.NextProtos = []string{"h2"}
	c.tr.DialTLSContext = func(ctx context.Context, _, a string, _ *tls.Config) (net.Conn, error) {
		conn, err := env.dial(ctx, s.network("tcp"), a)
		if err != nil {
			return nil, err
		}
		tc := tls.Client(conn, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		cs := tc.ConnectionState()
		c.mu.Lock()
		c.cert = certOf(&cs, cfg, name)
		c.mu.Unlock()
		if cs.NegotiatedProtocol != "h2" {
			tc.Close()
			return nil, errors.New("the server did not offer HTTP/2 (ALPN h2)")
		}
		return tc, nil
	}
	return c, nil
}

func (c *grpcClient) certificate() *Cert {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cert
}

func (c *grpcClient) close() { c.tr.CloseIdleConnections() }

// grpcStatusError is a non-OK grpc-status.
type grpcStatusError struct {
	code int
	msg  string
}

var grpcCodes = []string{"OK", "CANCELLED", "UNKNOWN", "INVALID_ARGUMENT", "DEADLINE_EXCEEDED", "NOT_FOUND",
	"ALREADY_EXISTS", "PERMISSION_DENIED", "RESOURCE_EXHAUSTED", "FAILED_PRECONDITION", "ABORTED", "OUT_OF_RANGE",
	"UNIMPLEMENTED", "INTERNAL", "UNAVAILABLE", "DATA_LOSS", "UNAUTHENTICATED"}

func (e *grpcStatusError) Error() string {
	name := "code " + strconv.Itoa(e.code)
	if e.code >= 0 && e.code < len(grpcCodes) {
		name = grpcCodes[e.code]
	}
	if e.msg == "" {
		return "gRPC status " + name
	}
	return "gRPC status " + name + ": " + e.msg
}

const grpcMaxMessage = 4 << 20

// call sends request messages on path and returns the response messages.
// A non-OK status is a *grpcStatusError.
func (c *grpcClient) call(ctx context.Context, path string, msgs ...[]byte) ([][]byte, error) {
	var body bytes.Buffer
	for _, m := range msgs {
		var hdr [5]byte
		binary.BigEndian.PutUint32(hdr[1:], uint32(len(m)))
		body.Write(hdr[:])
		body.Write(m)
	}
	u := &url.URL{Scheme: c.scheme, Host: c.host, Path: path}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body.Bytes()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("Te", "trailers")
	req.Header.Set("User-Agent", "wemanageit-uptime")
	if d, has := ctx.Deadline(); has {
		ms := max(time.Until(d).Milliseconds(), 1)
		if ms > 99999999 {
			req.Header.Set("Grpc-Timeout", strconv.FormatInt(min(ms/1000, 99999999), 10)+"S")
		} else {
			req.Header.Set("Grpc-Timeout", strconv.FormatInt(ms, 10)+"m")
		}
	}
	for k, v := range c.s.GRPC.Metadata {
		req.Header.Set(strings.ToLower(strings.TrimSpace(k)), v)
	}
	resp, err := c.tr.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if st := resp.Header.Get("Grpc-Status"); st != "" && st != "0" {
			return nil, grpcStatus(st, resp.Header.Get("Grpc-Message"))
		}
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/grpc") {
		return nil, fmt.Errorf("not a gRPC response (content type %q)", ct)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, grpcMaxMessage+1))
	if err != nil {
		return nil, err
	}
	if len(data) > grpcMaxMessage {
		return nil, errors.New("response larger than 4 MiB")
	}
	st, msg := resp.Trailer.Get("Grpc-Status"), resp.Trailer.Get("Grpc-Message")
	if st == "" {
		st, msg = resp.Header.Get("Grpc-Status"), resp.Header.Get("Grpc-Message")
	}
	if st == "" {
		return nil, errors.New("the server sent no grpc-status")
	}
	if st != "0" {
		return nil, grpcStatus(st, msg)
	}
	var out [][]byte
	for len(data) > 0 {
		if len(data) < 5 {
			return nil, errors.New("truncated gRPC frame")
		}
		if data[0] != 0 {
			return nil, errors.New("the server sent a compressed message")
		}
		n := binary.BigEndian.Uint32(data[1:5])
		if uint64(n) > uint64(len(data)-5) {
			return nil, errors.New("truncated gRPC frame")
		}
		out = append(out, data[5:5+n])
		data = data[5+n:]
	}
	return out, nil
}

func grpcStatus(code, msg string) error {
	n, err := strconv.Atoi(code)
	if err != nil {
		n = 2
	}
	if m, err := url.PathUnescape(msg); err == nil {
		msg = m
	}
	return &grpcStatusError{code: n, msg: msg}
}

var healthStatus = map[uint64]string{0: "UNKNOWN", 1: "SERVING", 2: "NOT_SERVING", 3: "SERVICE_UNKNOWN"}

func (c *grpcClient) health(ctx context.Context, service string) Result {
	var req []byte
	if service != "" {
		req = pbAppendBytes(req, 1, []byte(service))
	}
	resp, err := c.call(ctx, "/grpc.health.v1.Health/Check", req)
	if err != nil {
		return fail("health check: %s", c.errText(err))
	}
	if len(resp) != 1 {
		return fail("health check: expected one response message, got %d", len(resp))
	}
	fields, err := pbParse(resp[0])
	if err != nil {
		return fail("health check: %v", err)
	}
	var status uint64
	for _, f := range fields {
		if f.num == 1 && f.wt == pbVarint {
			status = f.v
		}
	}
	name := healthStatus[status]
	if name == "" {
		name = "status " + strconv.FormatUint(status, 10)
	}
	if status != 1 {
		return fail("%s", name)
	}
	return ok("%s", name)
}

func (c *grpcClient) errText(err error) string {
	var se *grpcStatusError
	if errors.As(err, &se) {
		return se.Error()
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return err.Error()
}

func (c *grpcClient) unary(ctx context.Context, g *GRPC) Result {
	service := strings.TrimPrefix(g.ServiceName, ".")
	path := "/" + service + "/" + g.Method
	raw, isRaw, err := grpcRawBody(g.Body)
	if err != nil {
		return fail("%v", err)
	}
	var reg *pbRegistry
	var method *pbMethod
	if !isRaw {
		reg, err = c.reflect(ctx, service)
		if err != nil {
			return fail("the body is JSON, which needs server reflection: %s; send base64:<protobuf> instead", c.errText(err))
		}
		method = reg.methods[service+"/"+g.Method]
		if method == nil {
			return fail("reflection does not list method %s", strings.TrimPrefix(path, "/"))
		}
		body := strings.TrimSpace(g.Body)
		if body == "" {
			body = "{}"
		}
		dec := json.NewDecoder(strings.NewReader(body))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return fail("body is not JSON: %v", err)
		}
		if raw, err = reg.encode(method.in, v, 0); err != nil {
			return Result{Message: "body: " + err.Error(), NoRetry: true}
		}
	} else if r, err := c.reflect(ctx, service); err == nil {
		// Reflection is optional here: it only makes the reply readable.
		if m := r.methods[service+"/"+g.Method]; m != nil {
			reg, method = r, m
		}
	}
	resp, err := c.call(ctx, path, raw)
	if err != nil {
		return fail("%s", c.errText(err))
	}
	if len(resp) != 1 {
		return fail("expected one response message, got %d", len(resp))
	}
	text := hex.EncodeToString(resp[0])
	if method != nil {
		if v, err := reg.decode(method.out, resp[0], 0); err == nil {
			if b, err := json.Marshal(v); err == nil {
				text = string(b)
			}
		}
	}
	shown := text
	if len(shown) > 200 {
		shown = shown[:200] + "…"
	}
	r := Result{Response: []byte(text)}
	if c.s.Keyword == "" {
		r.Up, r.Message = true, "response: "+shown
		return r
	}
	found := strings.Contains(text, c.s.Keyword)
	switch {
	case found && !c.s.InvertKeyword:
		r.Up, r.Message = true, fmt.Sprintf("keyword %q found", c.s.Keyword)
	case !found && c.s.InvertKeyword:
		r.Up, r.Message = true, fmt.Sprintf("keyword %q not found", c.s.Keyword)
	case found:
		r.Message = fmt.Sprintf("keyword %q found in %s", c.s.Keyword, shown)
	default:
		r.Message = fmt.Sprintf("keyword %q not found in %s", c.s.Keyword, shown)
	}
	r.NoRetry = !r.Up && c.s.RetryOnlyOnStatusCodeFailure
	return r
}

// reflect loads the descriptors of symbol (a service) and the files it
// depends on through server reflection, v1 then v1alpha.
func (c *grpcClient) reflect(ctx context.Context, symbol string) (*pbRegistry, error) {
	var lastErr error
	for _, svc := range []string{"grpc.reflection.v1.ServerReflection", "grpc.reflection.v1alpha.ServerReflection"} {
		reg, err := c.reflectWith(ctx, "/"+svc+"/ServerReflectionInfo", symbol)
		if err == nil {
			return reg, nil
		}
		lastErr = err
		var se *grpcStatusError
		if !errors.As(err, &se) || se.code != 12 {
			if !strings.HasPrefix(err.Error(), "HTTP 404") {
				break
			}
		}
	}
	return nil, lastErr
}

func (c *grpcClient) reflectWith(ctx context.Context, path, symbol string) (*pbRegistry, error) {
	reg := newPBRegistry()
	reqs := [][]byte{pbAppendBytes(nil, 4, []byte(symbol))}
	for round := 0; round < 8 && len(reqs) > 0; round++ {
		resps, err := c.call(ctx, path, reqs...)
		if err != nil {
			return nil, err
		}
		for _, r := range resps {
			fields, err := pbParse(r)
			if err != nil {
				return nil, fmt.Errorf("reflection: %v", err)
			}
			for _, f := range fields {
				switch {
				case f.num == 4 && f.wt == pbBytes:
					files, err := pbParse(f.b)
					if err != nil {
						return nil, fmt.Errorf("reflection: %v", err)
					}
					for _, fd := range files {
						if fd.num == 1 && fd.wt == pbBytes {
							if err := reg.addFile(fd.b); err != nil {
								return nil, fmt.Errorf("reflection: %v", err)
							}
						}
					}
				case f.num == 7 && f.wt == pbBytes:
					var code uint64
					var msg string
					ef, _ := pbParse(f.b)
					for _, e := range ef {
						if e.num == 1 && e.wt == pbVarint {
							code = e.v
						} else if e.num == 2 && e.wt == pbBytes {
							msg = string(e.b)
						}
					}
					if round == 0 {
						return nil, &grpcStatusError{code: int(code), msg: msg}
					}
				}
			}
		}
		reqs = nil
		for dep := range reg.missing() {
			reqs = append(reqs, pbAppendBytes(nil, 3, []byte(dep)))
			reg.files[dep] = true // asked once
		}
	}
	return reg, nil
}

// Protobuf wire format.

const (
	pbVarint  = 0
	pbFixed64 = 1
	pbBytes   = 2
	pbFixed32 = 5
)

type pbWireField struct {
	num int
	wt  int
	v   uint64
	b   []byte
}

func pbAppendVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func pbAppendTag(b []byte, num, wt int) []byte {
	return pbAppendVarint(b, uint64(num)<<3|uint64(wt))
}

func pbAppendBytes(b []byte, num int, v []byte) []byte {
	b = pbAppendTag(b, num, pbBytes)
	b = pbAppendVarint(b, uint64(len(v)))
	return append(b, v...)
}

func pbVarintAt(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i] < 0x80 {
			return v, i + 1, nil
		}
	}
	return 0, 0, errors.New("bad varint")
}

func pbParse(b []byte) ([]pbWireField, error) {
	var out []pbWireField
	for len(b) > 0 {
		tag, n, err := pbVarintAt(b)
		if err != nil {
			return nil, err
		}
		b = b[n:]
		f := pbWireField{num: int(tag >> 3), wt: int(tag & 7)}
		if f.num <= 0 {
			return nil, errors.New("bad field number")
		}
		switch f.wt {
		case pbVarint:
			if f.v, n, err = pbVarintAt(b); err != nil {
				return nil, err
			}
			b = b[n:]
		case pbFixed64:
			if len(b) < 8 {
				return nil, errors.New("truncated fixed64")
			}
			f.v, b = binary.LittleEndian.Uint64(b), b[8:]
		case pbFixed32:
			if len(b) < 4 {
				return nil, errors.New("truncated fixed32")
			}
			f.v, b = uint64(binary.LittleEndian.Uint32(b)), b[4:]
		case pbBytes:
			l, n, err := pbVarintAt(b)
			if err != nil {
				return nil, err
			}
			b = b[n:]
			if l > uint64(len(b)) {
				return nil, errors.New("truncated field")
			}
			f.b, b = b[:l], b[l:]
		default:
			return nil, fmt.Errorf("unsupported wire type %d", f.wt)
		}
		out = append(out, f)
	}
	return out, nil
}

// Descriptors loaded through reflection.

// Field types and labels of FieldDescriptorProto.
const (
	pbTDouble   = 1
	pbTFloat    = 2
	pbTInt64    = 3
	pbTUint64   = 4
	pbTInt32    = 5
	pbTFixed64  = 6
	pbTFixed32  = 7
	pbTBool     = 8
	pbTString   = 9
	pbTGroup    = 10
	pbTMessage  = 11
	pbTBytes    = 12
	pbTUint32   = 13
	pbTEnum     = 14
	pbTSfixed32 = 15
	pbTSfixed64 = 16
	pbTSint32   = 17
	pbTSint64   = 18

	pbLabelRepeated = 3
)

type pbRegistry struct {
	files   map[string]bool // loaded (or requested) files
	deps    map[string]bool
	msgs    map[string]*pbMsg
	enums   map[string]*pbEnum
	methods map[string]*pbMethod // "pkg.Service/Method"
}

type pbMsg struct {
	name     string
	fields   []*pbFieldDesc
	mapEntry bool
}

type pbFieldDesc struct {
	name, jsonName string
	num            int
	label, typ     int
	typeName       string
}

type pbEnum struct {
	byName map[string]int32
	byNum  map[int32]string
}

type pbMethod struct{ in, out string }

func newPBRegistry() *pbRegistry {
	return &pbRegistry{files: map[string]bool{}, deps: map[string]bool{}, msgs: map[string]*pbMsg{},
		enums: map[string]*pbEnum{}, methods: map[string]*pbMethod{}}
}

// missing lists dependencies not loaded yet.
func (r *pbRegistry) missing() map[string]bool {
	out := map[string]bool{}
	for d := range r.deps {
		if !r.files[d] {
			out[d] = true
		}
	}
	return out
}

// addFile reads a FileDescriptorProto.
func (r *pbRegistry) addFile(b []byte) error {
	fields, err := pbParse(b)
	if err != nil {
		return err
	}
	var name, pkg string
	for _, f := range fields {
		switch {
		case f.num == 1 && f.wt == pbBytes:
			name = string(f.b)
		case f.num == 2 && f.wt == pbBytes:
			pkg = string(f.b)
		}
	}
	r.files[name] = true
	prefix := ""
	if pkg != "" {
		prefix = pkg + "."
	}
	for _, f := range fields {
		if f.wt != pbBytes {
			continue
		}
		switch f.num {
		case 3:
			r.deps[string(f.b)] = true
		case 4:
			if err := r.addMessage(prefix, f.b); err != nil {
				return err
			}
		case 5:
			if err := r.addEnum(prefix, f.b); err != nil {
				return err
			}
		case 6:
			if err := r.addService(prefix, f.b); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *pbRegistry) addMessage(prefix string, b []byte) error {
	fields, err := pbParse(b)
	if err != nil {
		return err
	}
	m := &pbMsg{}
	for _, f := range fields {
		if f.num == 1 && f.wt == pbBytes {
			m.name = prefix + string(f.b)
		}
	}
	for _, f := range fields {
		if f.wt != pbBytes {
			continue
		}
		switch f.num {
		case 2:
			fd, err := pbParseField(f.b)
			if err != nil {
				return err
			}
			m.fields = append(m.fields, fd)
		case 3:
			if err := r.addMessage(m.name+".", f.b); err != nil {
				return err
			}
		case 4:
			if err := r.addEnum(m.name+".", f.b); err != nil {
				return err
			}
		case 7: // MessageOptions.map_entry
			opts, err := pbParse(f.b)
			if err != nil {
				return err
			}
			for _, o := range opts {
				if o.num == 7 && o.wt == pbVarint && o.v != 0 {
					m.mapEntry = true
				}
			}
		}
	}
	r.msgs[m.name] = m
	return nil
}

func pbParseField(b []byte) (*pbFieldDesc, error) {
	fields, err := pbParse(b)
	if err != nil {
		return nil, err
	}
	fd := &pbFieldDesc{}
	for _, f := range fields {
		switch {
		case f.num == 1 && f.wt == pbBytes:
			fd.name = string(f.b)
		case f.num == 3 && f.wt == pbVarint:
			fd.num = int(f.v)
		case f.num == 4 && f.wt == pbVarint:
			fd.label = int(f.v)
		case f.num == 5 && f.wt == pbVarint:
			fd.typ = int(f.v)
		case f.num == 6 && f.wt == pbBytes:
			fd.typeName = strings.TrimPrefix(string(f.b), ".")
		case f.num == 10 && f.wt == pbBytes:
			fd.jsonName = string(f.b)
		}
	}
	if fd.jsonName == "" {
		fd.jsonName = pbJSONName(fd.name)
	}
	return fd, nil
}

// pbJSONName is protoc's lowerCamelCase JSON name.
func pbJSONName(name string) string {
	var b strings.Builder
	upper := false
	for _, c := range name {
		if c == '_' {
			upper = true
			continue
		}
		if upper && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		upper = false
		b.WriteRune(c)
	}
	return b.String()
}

func (r *pbRegistry) addEnum(prefix string, b []byte) error {
	fields, err := pbParse(b)
	if err != nil {
		return err
	}
	e := &pbEnum{byName: map[string]int32{}, byNum: map[int32]string{}}
	var name string
	for _, f := range fields {
		switch {
		case f.num == 1 && f.wt == pbBytes:
			name = prefix + string(f.b)
		case f.num == 2 && f.wt == pbBytes:
			vf, err := pbParse(f.b)
			if err != nil {
				return err
			}
			var vn string
			var num int32
			for _, v := range vf {
				if v.num == 1 && v.wt == pbBytes {
					vn = string(v.b)
				} else if v.num == 2 && v.wt == pbVarint {
					num = int32(v.v)
				}
			}
			e.byName[vn] = num
			if _, dup := e.byNum[num]; !dup {
				e.byNum[num] = vn
			}
		}
	}
	r.enums[name] = e
	return nil
}

func (r *pbRegistry) addService(prefix string, b []byte) error {
	fields, err := pbParse(b)
	if err != nil {
		return err
	}
	var svc string
	for _, f := range fields {
		if f.num == 1 && f.wt == pbBytes {
			svc = prefix + string(f.b)
		}
	}
	for _, f := range fields {
		if f.num != 2 || f.wt != pbBytes {
			continue
		}
		mf, err := pbParse(f.b)
		if err != nil {
			return err
		}
		var name string
		m := &pbMethod{}
		for _, x := range mf {
			if x.wt != pbBytes {
				continue
			}
			switch x.num {
			case 1:
				name = string(x.b)
			case 2:
				m.in = strings.TrimPrefix(string(x.b), ".")
			case 3:
				m.out = strings.TrimPrefix(string(x.b), ".")
			}
		}
		r.methods[svc+"/"+name] = m
	}
	return nil
}

// JSON to protobuf.

const pbMaxDepth = 32

var pbWrappers = map[string]int{
	"google.protobuf.DoubleValue": pbTDouble, "google.protobuf.FloatValue": pbTFloat,
	"google.protobuf.Int64Value": pbTInt64, "google.protobuf.UInt64Value": pbTUint64,
	"google.protobuf.Int32Value": pbTInt32, "google.protobuf.UInt32Value": pbTUint32,
	"google.protobuf.BoolValue": pbTBool, "google.protobuf.StringValue": pbTString,
	"google.protobuf.BytesValue": pbTBytes,
}

// pbJSONOnlyTypes have special JSON forms the encoder does not implement.
var pbJSONOnlyTypes = map[string]bool{
	"google.protobuf.Timestamp": true, "google.protobuf.Duration": true, "google.protobuf.Struct": true,
	"google.protobuf.Value": true, "google.protobuf.ListValue": true, "google.protobuf.Any": true,
	"google.protobuf.FieldMask": true,
}

// encode turns a JSON value (decoded with UseNumber) into message msg.
func (r *pbRegistry) encode(msg string, v any, depth int) ([]byte, error) {
	if depth > pbMaxDepth {
		return nil, errors.New("message nested too deeply")
	}
	if wt, isWrapper := pbWrappers[msg]; isWrapper {
		if _, isObj := v.(map[string]any); !isObj {
			return r.encodeValue(nil, &pbFieldDesc{name: "value", num: 1, typ: wt}, v, depth)
		}
	}
	m := r.msgs[msg]
	if m == nil {
		return nil, fmt.Errorf("message type %s is not in the reflected descriptors", msg)
	}
	if pbJSONOnlyTypes[msg] {
		return nil, fmt.Errorf("%s fields are not supported in JSON bodies; use base64:<protobuf>", msg)
	}
	obj, isObj := v.(map[string]any)
	if v == nil {
		return nil, nil
	}
	if !isObj {
		return nil, fmt.Errorf("%s must be a JSON object", msg)
	}
	var out []byte
	for key, val := range obj {
		f := m.field(key)
		if f == nil {
			return nil, fmt.Errorf("%s has no field %q", msg, key)
		}
		if val == nil {
			continue
		}
		var err error
		switch {
		case f.label == pbLabelRepeated && f.typ == pbTMessage && r.msgs[f.typeName] != nil && r.msgs[f.typeName].mapEntry:
			entries, isObj := val.(map[string]any)
			if !isObj {
				return nil, fmt.Errorf("field %q is a map and needs a JSON object", key)
			}
			entry := r.msgs[f.typeName]
			kf, vf := entry.byNum(1), entry.byNum(2)
			if kf == nil || vf == nil {
				return nil, fmt.Errorf("field %q: bad map entry", key)
			}
			for k, ev := range entries {
				var kv any = k
				if kf.typ == pbTBool {
					kv = k == "true"
				} else if kf.typ != pbTString {
					kv = json.Number(k)
				}
				var e []byte
				if e, err = r.encodeValue(e, kf, kv, depth); err != nil {
					return nil, fmt.Errorf("field %q: %v", key, err)
				}
				if e, err = r.encodeValue(e, vf, ev, depth); err != nil {
					return nil, fmt.Errorf("field %q: %v", key, err)
				}
				out = pbAppendBytes(out, f.num, e)
			}
		case f.label == pbLabelRepeated:
			list, isList := val.([]any)
			if !isList {
				return nil, fmt.Errorf("field %q is repeated and needs a JSON array", key)
			}
			for _, item := range list {
				if out, err = r.encodeValue(out, f, item, depth); err != nil {
					return nil, fmt.Errorf("field %q: %v", key, err)
				}
			}
		default:
			if out, err = r.encodeValue(out, f, val, depth); err != nil {
				return nil, fmt.Errorf("field %q: %v", key, err)
			}
		}
	}
	return out, nil
}

func (m *pbMsg) field(key string) *pbFieldDesc {
	for _, f := range m.fields {
		if f.jsonName == key || f.name == key {
			return f
		}
	}
	return nil
}

func (m *pbMsg) byNum(n int) *pbFieldDesc {
	for _, f := range m.fields {
		if f.num == n {
			return f
		}
	}
	return nil
}

func pbNumber(v any) (string, error) {
	switch x := v.(type) {
	case json.Number:
		return x.String(), nil
	case string:
		return strings.TrimSpace(x), nil
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), nil
	}
	return "", fmt.Errorf("expected a number, got %s", jsonKind(v))
}

func jsonKind(v any) string {
	switch v.(type) {
	case map[string]any:
		return "an object"
	case []any:
		return "an array"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case nil:
		return "null"
	}
	return "a number"
}

func pbInt(v any, bits int) (int64, error) {
	s, err := pbNumber(v)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(s, 10, bits)
	if err != nil {
		f, ferr := strconv.ParseFloat(s, 64)
		if ferr != nil || f != math.Trunc(f) || f < math.MinInt64 || f > math.MaxInt64 {
			return 0, fmt.Errorf("%q is not a %d-bit integer", s, bits)
		}
		n = int64(f)
	}
	return n, nil
}

func pbUint(v any, bits int) (uint64, error) {
	s, err := pbNumber(v)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseUint(s, 10, bits)
	if err != nil {
		return 0, fmt.Errorf("%q is not an unsigned %d-bit integer", s, bits)
	}
	return n, nil
}

func pbFloat(v any) (float64, error) {
	s, err := pbNumber(v)
	if err != nil {
		return 0, err
	}
	switch s {
	case "NaN":
		return math.NaN(), nil
	case "Infinity":
		return math.Inf(1), nil
	case "-Infinity":
		return math.Inf(-1), nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	return f, nil
}

// encodeValue appends one (non-repeated) value of field f.
func (r *pbRegistry) encodeValue(b []byte, f *pbFieldDesc, v any, depth int) ([]byte, error) {
	switch f.typ {
	case pbTDouble:
		x, err := pbFloat(v)
		if err != nil {
			return nil, err
		}
		b = pbAppendTag(b, f.num, pbFixed64)
		return binary.LittleEndian.AppendUint64(b, math.Float64bits(x)), nil
	case pbTFloat:
		x, err := pbFloat(v)
		if err != nil {
			return nil, err
		}
		b = pbAppendTag(b, f.num, pbFixed32)
		return binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(x))), nil
	case pbTInt64, pbTInt32, pbTSint64, pbTSint32, pbTSfixed64, pbTSfixed32:
		bits := 64
		if f.typ == pbTInt32 || f.typ == pbTSint32 || f.typ == pbTSfixed32 {
			bits = 32
		}
		n, err := pbInt(v, bits)
		if err != nil {
			return nil, err
		}
		switch f.typ {
		case pbTSint64, pbTSint32:
			return pbAppendVarint(pbAppendTag(b, f.num, pbVarint), uint64(n<<1)^uint64(n>>63)), nil
		case pbTSfixed64:
			return binary.LittleEndian.AppendUint64(pbAppendTag(b, f.num, pbFixed64), uint64(n)), nil
		case pbTSfixed32:
			return binary.LittleEndian.AppendUint32(pbAppendTag(b, f.num, pbFixed32), uint32(int32(n))), nil
		}
		return pbAppendVarint(pbAppendTag(b, f.num, pbVarint), uint64(n)), nil
	case pbTUint64, pbTUint32, pbTFixed64, pbTFixed32:
		bits := 64
		if f.typ == pbTUint32 || f.typ == pbTFixed32 {
			bits = 32
		}
		n, err := pbUint(v, bits)
		if err != nil {
			return nil, err
		}
		switch f.typ {
		case pbTFixed64:
			return binary.LittleEndian.AppendUint64(pbAppendTag(b, f.num, pbFixed64), n), nil
		case pbTFixed32:
			return binary.LittleEndian.AppendUint32(pbAppendTag(b, f.num, pbFixed32), uint32(n)), nil
		}
		return pbAppendVarint(pbAppendTag(b, f.num, pbVarint), n), nil
	case pbTBool:
		x, isBool := v.(bool)
		if !isBool {
			return nil, fmt.Errorf("expected a boolean, got %s", jsonKind(v))
		}
		n := uint64(0)
		if x {
			n = 1
		}
		return pbAppendVarint(pbAppendTag(b, f.num, pbVarint), n), nil
	case pbTString:
		x, isStr := v.(string)
		if !isStr {
			return nil, fmt.Errorf("expected a string, got %s", jsonKind(v))
		}
		return pbAppendBytes(b, f.num, []byte(x)), nil
	case pbTBytes:
		x, isStr := v.(string)
		if !isStr {
			return nil, fmt.Errorf("expected a base64 string, got %s", jsonKind(v))
		}
		raw, err := base64.StdEncoding.DecodeString(x)
		if err != nil {
			if raw, err = base64.URLEncoding.DecodeString(x); err != nil {
				return nil, errors.New("bytes must be base64")
			}
		}
		return pbAppendBytes(b, f.num, raw), nil
	case pbTEnum:
		e := r.enums[f.typeName]
		var n int64
		if name, isStr := v.(string); isStr && e != nil {
			num, known := e.byName[name]
			if !known {
				return nil, fmt.Errorf("%q is not a value of %s", name, f.typeName)
			}
			n = int64(num)
		} else {
			var err error
			if n, err = pbInt(v, 32); err != nil {
				return nil, err
			}
		}
		return pbAppendVarint(pbAppendTag(b, f.num, pbVarint), uint64(n)), nil
	case pbTMessage:
		sub, err := r.encode(f.typeName, v, depth+1)
		if err != nil {
			return nil, err
		}
		return pbAppendBytes(b, f.num, sub), nil
	}
	return nil, fmt.Errorf("field type %d is not supported in JSON bodies; use base64:<protobuf>", f.typ)
}

// Protobuf to JSON.

// decode turns message msg into a JSON-ready value (protojson's shapes:
// 64-bit integers as strings, enums by name, bytes as base64).
func (r *pbRegistry) decode(msg string, b []byte, depth int) (any, error) {
	if depth > pbMaxDepth {
		return nil, errors.New("message nested too deeply")
	}
	m := r.msgs[msg]
	if m == nil {
		return nil, fmt.Errorf("unknown message type %s", msg)
	}
	fields, err := pbParse(b)
	if err != nil {
		return nil, err
	}
	if _, isWrapper := pbWrappers[msg]; isWrapper {
		out := map[string]any{}
		for _, wf := range fields {
			if f := m.byNum(wf.num); f != nil {
				out[f.jsonName], _ = r.decodeValue(f, wf, depth)
			}
		}
		return out["value"], nil
	}
	out := map[string]any{}
	for _, wf := range fields {
		f := m.byNum(wf.num)
		if f == nil {
			continue
		}
		isMap := f.typ == pbTMessage && r.msgs[f.typeName] != nil && r.msgs[f.typeName].mapEntry
		switch {
		case isMap:
			entry := r.msgs[f.typeName]
			ef, err := pbParse(wf.b)
			if err != nil {
				return nil, err
			}
			var k, v any
			for _, x := range ef {
				if d := entry.byNum(x.num); d != nil {
					val, err := r.decodeValue(d, x, depth)
					if err != nil {
						return nil, err
					}
					if x.num == 1 {
						k = val
					} else {
						v = val
					}
				}
			}
			mm, _ := out[f.jsonName].(map[string]any)
			if mm == nil {
				mm = map[string]any{}
				out[f.jsonName] = mm
			}
			mm[fmt.Sprint(k)] = v
		case f.label == pbLabelRepeated && wf.wt == pbBytes && f.typ != pbTString && f.typ != pbTBytes && f.typ != pbTMessage:
			vals, err := r.decodePacked(f, wf.b)
			if err != nil {
				return nil, err
			}
			list, _ := out[f.jsonName].([]any)
			out[f.jsonName] = append(list, vals...)
		default:
			val, err := r.decodeValue(f, wf, depth)
			if err != nil {
				return nil, err
			}
			if f.label == pbLabelRepeated {
				list, _ := out[f.jsonName].([]any)
				out[f.jsonName] = append(list, val)
			} else {
				out[f.jsonName] = val
			}
		}
	}
	return out, nil
}

func (r *pbRegistry) decodePacked(f *pbFieldDesc, b []byte) ([]any, error) {
	var out []any
	for len(b) > 0 {
		wf := pbWireField{num: f.num}
		switch f.typ {
		case pbTDouble, pbTFixed64, pbTSfixed64:
			if len(b) < 8 {
				return nil, errors.New("truncated packed field")
			}
			wf.wt, wf.v, b = pbFixed64, binary.LittleEndian.Uint64(b), b[8:]
		case pbTFloat, pbTFixed32, pbTSfixed32:
			if len(b) < 4 {
				return nil, errors.New("truncated packed field")
			}
			wf.wt, wf.v, b = pbFixed32, uint64(binary.LittleEndian.Uint32(b)), b[4:]
		default:
			v, n, err := pbVarintAt(b)
			if err != nil {
				return nil, err
			}
			wf.wt, wf.v, b = pbVarint, v, b[n:]
		}
		val, err := r.decodeValue(f, wf, 0)
		if err != nil {
			return nil, err
		}
		out = append(out, val)
	}
	return out, nil
}

func (r *pbRegistry) decodeValue(f *pbFieldDesc, wf pbWireField, depth int) (any, error) {
	switch f.typ {
	case pbTDouble:
		return pbJSONFloat(math.Float64frombits(wf.v)), nil
	case pbTFloat:
		return pbJSONFloat(float64(math.Float32frombits(uint32(wf.v)))), nil
	case pbTInt64, pbTSfixed64:
		return strconv.FormatInt(int64(wf.v), 10), nil
	case pbTUint64, pbTFixed64:
		return strconv.FormatUint(wf.v, 10), nil
	case pbTSint64:
		return strconv.FormatInt(int64(wf.v>>1)^-int64(wf.v&1), 10), nil
	case pbTInt32, pbTSfixed32:
		return int32(wf.v), nil
	case pbTSint32:
		return int32(wf.v>>1) ^ -int32(wf.v&1), nil
	case pbTUint32, pbTFixed32:
		return uint32(wf.v), nil
	case pbTBool:
		return wf.v != 0, nil
	case pbTString:
		return string(wf.b), nil
	case pbTBytes:
		return base64.StdEncoding.EncodeToString(wf.b), nil
	case pbTEnum:
		if e := r.enums[f.typeName]; e != nil {
			if name, known := e.byNum[int32(wf.v)]; known {
				return name, nil
			}
		}
		return int32(wf.v), nil
	case pbTMessage:
		return r.decode(f.typeName, wf.b, depth+1)
	}
	return hex.EncodeToString(wf.b), nil
}

func pbJSONFloat(f float64) any {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	return f
}
