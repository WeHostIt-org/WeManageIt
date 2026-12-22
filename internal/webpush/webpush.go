// Package webpush sends Web Push messages: the payload encryption of
// RFC 8291 (aes128gcm, RFC 8188) and the application server identification
// of RFC 8292 (VAPID), with the standard library only. It knows nothing
// about people or devices; the push module does.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// recordSize is the one record a message is sent in.
	recordSize = 4096
	// MaxPayload is the longest message a push service has to accept: the
	// 4096-byte body less the header (86), the tag (16) and the delimiter.
	MaxPayload = recordSize - 86 - 16 - 1
	// tokenLife is how long a VAPID token is good for; RFC 8292 allows a
	// day.
	tokenLife = 12 * time.Hour
)

var (
	// ErrGone says the subscription no longer exists: the browser removed
	// it, or the person took the permission back. It is not tried again.
	ErrGone = errors.New("The browser no longer accepts push notifications on this device; turn them on again there")
	// ErrTooLarge says a payload does not fit in one message.
	ErrTooLarge = errors.New("The push message is too large")
)

// StatusError is a push service's refusal.
type StatusError struct {
	Status int
	// RetryAfter is how long the service asked to wait, or 0.
	RetryAfter time.Duration
}

func (e StatusError) Error() string {
	return "The push service answered " + strconv.Itoa(e.Status)
}

// Permanent reports whether trying again cannot help.
func (e StatusError) Permanent() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != http.StatusTooManyRequests && e.Status != http.StatusRequestTimeout
}

var b64 = base64.RawURLEncoding

// decode reads base64url, with or without padding.
func decode(s string) ([]byte, error) { return b64.DecodeString(strings.TrimRight(s, "=")) }

// Keys is an application server's VAPID key pair.
type Keys struct{ private *ecdsa.PrivateKey }

// NewKeys makes a key pair.
func NewKeys() (Keys, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return Keys{k}, err
}

// ParseKeys reads a pair from its private key, as Private wrote it.
func ParseKeys(private string) (Keys, error) {
	raw, err := decode(private)
	if err != nil {
		return Keys{}, errors.New("The push key cannot be read")
	}
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return Keys{}, errors.New("The push key cannot be read")
	}
	return Keys{k}, nil
}

// Private is the private key, base64url. It is a secret: seal it.
func (k Keys) Private() string {
	raw, err := k.private.Bytes()
	if err != nil {
		return ""
	}
	return b64.EncodeToString(raw)
}

// Public is the public key browsers subscribe with (applicationServerKey).
func (k Keys) Public() string {
	raw, err := k.private.PublicKey.Bytes()
	if err != nil {
		return ""
	}
	return b64.EncodeToString(raw)
}

// String and GoString keep the private key out of logs.
func (k Keys) String() string   { return "webpush.Keys(" + k.Public() + ")" }
func (k Keys) GoString() string { return k.String() }

// Authorization is the VAPID header for a push service's endpoint. subject
// is a https: or mailto: address the service may use to reach the sender.
func (k Keys) Authorization(endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", errors.New("The push address is not a web address")
	}
	claims, err := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(tokenLife).Unix(), "sub": subject})
	if err != nil {
		return "", err
	}
	signed := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, k.private, sum[:])
	if err != nil {
		return "", errors.New("Could not sign the push message")
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signed + "." + b64.EncodeToString(sig) + ", k=" + k.Public(), nil
}

// Subscription is what a browser gives when it subscribes. All of it is
// secret: whoever has it, and the VAPID key, can send to the device.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

// Validate refuses a subscription no browser makes. The endpoint's host is
// checked again, against the outbound rules, when a message is sent.
func (s Subscription) Validate() error {
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(s.Endpoint) > 2048 {
		return errors.New("The browser's push address is not a https address")
	}
	if _, _, err := s.keys(); err != nil {
		return err
	}
	return nil
}

// Host is the push service's host, without a port.
func (s Subscription) Host() string {
	u, err := url.Parse(s.Endpoint)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func (s Subscription) keys() (*ecdh.PublicKey, []byte, error) {
	raw, err := decode(s.P256dh)
	if err != nil {
		return nil, nil, errors.New("The browser's push key cannot be read")
	}
	pub, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, nil, errors.New("The browser's push key cannot be read")
	}
	auth, err := decode(s.Auth)
	if err != nil || len(auth) != 16 {
		return nil, nil, errors.New("The browser's push secret cannot be read")
	}
	return pub, auth, nil
}

// Encrypt seals a payload for the subscription's browser.
func Encrypt(s Subscription, payload []byte) ([]byte, error) {
	own, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err = rand.Read(salt); err != nil {
		return nil, err
	}
	return encrypt(s, payload, own, salt)
}

func encrypt(s Subscription, payload []byte, own *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, ErrTooLarge
	}
	theirs, auth, err := s.keys()
	if err != nil {
		return nil, err
	}
	shared, err := own.ECDH(theirs)
	if err != nil {
		return nil, errors.New("The browser's push key cannot be used")
	}
	ownPub := own.PublicKey().Bytes()
	// RFC 8291 §3.3: the shared secret and the subscription's secret make
	// the input keying material; RFC 8188 §2.2 makes the key and nonce.
	ikm, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(theirs.Bytes())+string(ownPub), 32)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 86+len(payload)+17)
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(ownPub)))
	out = append(out, ownPub...)
	// 0x02 ends the last (and only) record.
	return gcm.Seal(out, nonce, append(bytes.Clone(payload), 2), nil), nil
}

// Options say how a push service treats a message.
type Options struct {
	// TTL is how long the service keeps it for a device that is offline.
	TTL time.Duration
	// Urgency is very-low, low, normal or high.
	Urgency string
	// Topic replaces an undelivered message with the same topic. Any text:
	// it is hashed, so the service learns nothing from it.
	Topic string
}

// Send encrypts and sends one message. ErrGone means the subscription is
// to be forgotten; a StatusError is any other refusal. Errors never carry
// the endpoint.
func Send(ctx context.Context, client *http.Client, k Keys, subject string, s Subscription, payload []byte, o Options) error {
	if err := s.Validate(); err != nil {
		return err
	}
	body, err := Encrypt(s, payload)
	if err != nil {
		return err
	}
	authorization, err := k.Authorization(s.Endpoint, subject, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("The push address is not a web address")
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(o.TTL.Seconds())))
	if o.Urgency != "" {
		req.Header.Set("Urgency", o.Urgency)
	}
	if o.Topic != "" {
		sum := sha256.Sum256([]byte(o.Topic))
		req.Header.Set("Topic", b64.EncodeToString(sum[:24]))
	}
	res, err := client.Do(req)
	if err != nil {
		// A *url.Error names the endpoint, which is a secret.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("Could not reach the push service: %w", err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrGone
	}
	e := StatusError{Status: res.StatusCode}
	if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && n > 0 {
		e.RetryAfter = min(time.Duration(n)*time.Second, time.Hour)
	}
	return e
}
