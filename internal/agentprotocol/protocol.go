// Package agentprotocol defines the outbound agent protocol. Requests are signed
// inside verified HTTPS so reverse proxies never need to forward client identity.
package agentprotocol

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"time"
)

type Enrollment struct{ Key, Name, CSR string }
type Identity struct{ ID, Certificate, PrivateKey string }
type Task struct {
	ID, Kind, Method, Path, Action, Project, Definition string
	Header                                              http.Header
	Body                                                []byte
	Deadline                                            time.Time
}
type Result struct {
	ID       string
	Sequence int
	Status   int
	Header   http.Header
	Body     []byte
	Done     bool
	Error    string
}

func Message(r *http.Request, body []byte) []byte {
	h := sha256.Sum256(body)
	return []byte(r.Method + "\n" + r.URL.RequestURI() + "\n" + r.Header.Get("X-WMI-Time") + "\n" + r.Header.Get("X-WMI-Nonce") + "\n" + hex.EncodeToString(h[:]))
}
func Sign(r *http.Request, body []byte, certificate string, key ed25519.PrivateKey) {
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	r.Header.Set("X-WMI-Certificate", certificate)
	r.Header.Set("X-WMI-Time", strconv.FormatInt(time.Now().Unix(), 10))
	r.Header.Set("X-WMI-Nonce", base64.RawURLEncoding.EncodeToString(nonce))
	r.Header.Set("X-WMI-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(key, Message(r, body))))
}
