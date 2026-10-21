package pluginkit

import (
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// An index names its channel, serial and expiry together or not at all,
// and verifies against any of several keys and signatures, for rotation.
func TestIndexFreshnessAndRotation(t *testing.T) {
	var m Manifest
	_ = json.Unmarshal([]byte(sample), &m)
	oldPub, oldPriv, _ := GenerateKey(rand.Reader)
	newPub, newPriv, _ := GenerateKey(rand.Reader)
	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	index, _ := json.Marshal(Index{Name: "Example", Channel: "v2", Serial: 42, Expires: expires, Plugins: []Entry{{Manifest: m, Bundle: "a.wmip", SHA256: strings.Repeat("a", 64)}}})
	sigOld, _ := Sign(index, oldPriv)
	sigNew, _ := Sign(index, newPriv)

	x, err := Verify(index, sigNew, oldPub+", "+newPub)
	if err != nil || x.Channel != "v2" || x.Serial != 42 || !x.Expires.Equal(expires) || x.Legacy() {
		t.Fatalf("verified index: %+v %v", x, err)
	}
	if _, err = Verify(index, sigOld+"\n"+sigNew+"\n", newPub); err != nil {
		t.Fatalf("one of several signatures is enough: %v", err)
	}
	if _, err = Verify(index, sigOld, newPub); err == nil {
		t.Fatal("a signature by a key not listed must fail")
	}
	if _, err = ParsePublicKeys(" , "); err == nil {
		t.Fatal("an empty key list must be refused")
	}
	if _, err = ParsePublicKeys(newPub + ",ed25519:short"); err == nil {
		t.Fatal("a malformed key in a list must be refused")
	}

	partial, _ := json.Marshal(Index{Name: "Example", Serial: 42, Plugins: []Entry{}})
	sig, _ := Sign(partial, newPriv)
	if _, err = Verify(partial, sig, newPub); err == nil || !strings.Contains(err.Error(), "together") {
		t.Fatalf("a serial without channel and expiry must be refused: %v", err)
	}
	legacy, _ := json.Marshal(Index{Name: "Example", Plugins: []Entry{}})
	sig, _ = Sign(legacy, newPriv)
	if x, err = Verify(legacy, sig, newPub); err != nil || !x.Legacy() || strings.Contains(string(legacy), "expires") {
		t.Fatalf("legacy index: %+v %v %s", x, err, legacy)
	}
}
