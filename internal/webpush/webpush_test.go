package webpush

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The example of RFC 8291, appendix A.
const (
	rfcText    = "When I grow up, I want to be a watermelon"
	rfcOwn     = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
	rfcBrowser = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	rfcAuth    = "BTBZMqHH6r4Tts7J_aSIgg"
	rfcSalt    = "DGv6ra1nlYgDCS1FRnbzlw"
	rfcMessage = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
)

func TestEncryptMatchesTheStandard(t *testing.T) {
	raw, _ := decode(rfcOwn)
	own, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	salt, _ := decode(rfcSalt)
	got, err := encrypt(Subscription{Endpoint: "https://push.example.com/x", P256dh: rfcBrowser, Auth: rfcAuth}, []byte(rfcText), own, salt)
	if err != nil {
		t.Fatal(err)
	}
	if b64.EncodeToString(got) != rfcMessage {
		t.Fatalf("message differs from RFC 8291:\n%s", b64.EncodeToString(got))
	}
}

// browser is a subscription with the keys to read what it receives.
type browser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newBrowser(t *testing.T, endpoint string) (browser, Subscription) {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return browser{key, auth}, Subscription{Endpoint: endpoint, P256dh: b64.EncodeToString(key.PublicKey().Bytes()), Auth: b64.EncodeToString(auth)}
}

func (b browser) open(t *testing.T, message []byte) string {
	t.Helper()
	salt, pub, sealed := message[:16], message[21:86], message[86:]
	theirs, err := ecdh.P256().NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := b.key.ECDH(theirs)
	ikm, _ := hkdf.Key(sha256.New, shared, b.auth, "WebPush: info\x00"+string(b.key.PublicKey().Bytes())+string(pub), 32)
	key, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		t.Fatalf("the browser cannot read the message: %v", err)
	}
	if plain[len(plain)-1] != 2 {
		t.Fatal("the last record is not marked")
	}
	return string(plain[:len(plain)-1])
}

func TestPayloadLimit(t *testing.T) {
	b, s := newBrowser(t, "https://push.example.com/x")
	full := strings.Repeat("a", MaxPayload)
	got, err := Encrypt(s, []byte(full))
	if err != nil || len(got) != recordSize {
		t.Fatalf("the longest payload: %d bytes, %v", len(got), err)
	}
	if b.open(t, got) != full {
		t.Fatal("the longest payload changed")
	}
	if _, err = Encrypt(s, []byte(full+"a")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("one byte too many: %v", err)
	}
}

func TestKeysAndAuthorization(t *testing.T) {
	k, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseKeys(k.Private())
	if err != nil || again.Public() != k.Public() {
		t.Fatalf("keys do not survive storing: %v", err)
	}
	for _, s := range []string{fmt.Sprint(k), fmt.Sprintf("%+v", k), fmt.Sprintf("%#v", k)} {
		if strings.Contains(s, k.Private()) {
			t.Fatal("printing the keys shows the private key")
		}
	}
	if _, err = ParseKeys("AAAA"); err == nil || strings.Contains(err.Error(), "AAAA") {
		t.Fatalf("a bad key: %v", err)
	}
	now := time.Now()
	header, err := k.Authorization("https://push.example.com:8443/send/secret-path", "https://ops.example.com", now)
	if err != nil {
		t.Fatal(err)
	}
	rest, ok := strings.CutPrefix(header, "vapid t=")
	token, pub, ok2 := strings.Cut(rest, ", k=")
	if !ok || !ok2 || pub != k.Public() || strings.Contains(header, "secret-path") {
		t.Fatalf("header %q", header)
	}
	part := strings.Split(token, ".")
	raw, _ := decode(part[1])
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	if err = json.Unmarshal(raw, &claims); err != nil || claims.Aud != "https://push.example.com:8443" || claims.Sub != "https://ops.example.com" ||
		claims.Exp <= now.Unix() || claims.Exp > now.Add(24*time.Hour).Unix() {
		t.Fatalf("claims %+v %v", claims, err)
	}
	rawPub, _ := decode(pub)
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), rawPub)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := decode(part[2])
	sum := sha256.Sum256([]byte(part[0] + "." + part[1]))
	if len(sig) != 64 || !ecdsa.Verify(key, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("the signature does not verify")
	}
}

func TestValidate(t *testing.T) {
	_, good := newBrowser(t, "https://push.example.com/x")
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Subscription){
		"http":       func(s *Subscription) { s.Endpoint = "http://push.example.com/x" },
		"no host":    func(s *Subscription) { s.Endpoint = "https:///x" },
		"a password": func(s *Subscription) { s.Endpoint = "https://a:b@push.example.com/x" },
		"too long":   func(s *Subscription) { s.Endpoint += strings.Repeat("x", 2048) },
		"no key":     func(s *Subscription) { s.P256dh = "" },
		"wrong key":  func(s *Subscription) { s.P256dh = b64.EncodeToString(make([]byte, 65)) },
		"no secret":  func(s *Subscription) { s.Auth = "" },
	} {
		s := good
		change(&s)
		if s.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestSend(t *testing.T) {
	status, headers, body := 201, http.Header{}, []byte{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header.Clone()
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(status)
	}))
	defer srv.Close()
	b, s := newBrowser(t, srv.URL+"/secret-path")
	k, _ := NewKeys()
	send := func() error {
		return Send(context.Background(), srv.Client(), k, "https://ops.example.com", s, []byte("hello"), Options{TTL: time.Hour, Urgency: "high", Topic: "incident:1"})
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	if b.open(t, body) != "hello" || headers.Get("TTL") != "3600" || headers.Get("Urgency") != "high" || headers.Get("Content-Encoding") != "aes128gcm" {
		t.Fatalf("message %v", headers)
	}
	if topic := headers.Get("Topic"); len(topic) != 32 || strings.Contains(topic, "incident") {
		t.Fatalf("topic %q", topic)
	}
	for _, code := range []int{404, 410} {
		if status = code; !errors.Is(send(), ErrGone) {
			t.Fatalf("%d is not gone", code)
		}
	}
	status = 429
	var refused StatusError
	if err := send(); !errors.As(err, &refused) || refused.Permanent() || refused.RetryAfter != 30*time.Second {
		t.Fatalf("429: %+v", refused)
	}
	status = 403
	if err := send(); !errors.As(err, &refused) || !refused.Permanent() {
		t.Fatalf("403: %+v", refused)
	}
	srv.Close()
	if err := send(); err == nil || strings.Contains(err.Error(), "secret-path") {
		t.Fatalf("a failure names the endpoint: %v", err)
	}
}
