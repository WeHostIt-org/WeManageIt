package auth

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func ldapFixture(t *testing.T) (string, string) {
	t.Helper()
	seed := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	config := seed.TLS.Clone()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: seed.Certificate().Raw}))
	seed.Close()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	connections := []net.Conn{}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections = append(connections, conn)
			mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer conn.Close()
				for {
					packet, err := ber.ReadPacket(conn)
					if err != nil {
						return
					}
					if len(packet.Children) < 2 {
						return
					}
					id := packet.Children[0].Value.(int64)
					op := packet.Children[1]
					send := func(response *ber.Packet) {
						outer := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
						outer.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, id, ""))
						outer.AppendChild(response)
						conn.Write(outer.Bytes())
					}
					result := func(tag ber.Tag, code int) {
						p := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "")
						p.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, int64(code), ""))
						p.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", ""))
						p.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", ""))
						send(p)
					}
					switch op.Tag {
					case 0:
						dn := op.Children[1].Value.(string)
						password := op.Children[2].Data.String()
						if (dn == "cn=reader,dc=example,dc=org" && password == "search-password") || (dn == "uid=alice,dc=example,dc=org" && password == testPassword) {
							result(1, 0)
						} else {
							result(1, 49)
						}
					case 3:
						filter, _ := ldap.DecompileFilter(op.Children[6])
						if filter == "(objectClass=person)" || filter == "(&(objectClass=person)(uid=alice))" {
							entry := ber.Encode(ber.ClassApplication, ber.TypeConstructed, 4, nil, "")
							entry.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "uid=alice,dc=example,dc=org", ""))
							attrs := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
							for name, value := range map[string]string{"uid": "alice", "entryUUID": "stable-alice-id"} {
								a := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
								a.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, name, ""))
								set := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "")
								set.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, value, ""))
								a.AppendChild(set)
								attrs.AppendChild(a)
							}
							entry.AppendChild(attrs)
							send(entry)
						}
						result(5, 0)
					case 2:
						return
					default:
						return
					}
				}
			}()
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		mu.Lock()
		for _, c := range connections {
			c.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	return "ldaps://" + listener.Addr().String(), ca
}
func TestLDAPTLSLoginAndDirectorySynchronization(t *testing.T) {
	f := fixture(t)
	address, ca := ldapFixture(t)
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{Approval: false}, f.admin, 200)
	cfg := DirectoryConfig{BindDN: "cn=reader,dc=example,dc=org", BaseDN: "dc=example,dc=org", UserAttribute: "uid", IDAttribute: "entryUUID", Filter: "(objectClass=person)", Provision: true, SyncMinutes: 15}
	p := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers", providerInput{Provider: Provider{Name: "Directory", Kind: "ldap", Issuer: address, Enabled: true, Directory: cfg}, BindPassword: "search-password", CA: ca}, f.admin, 200))
	f.call(t, "POST", "/api/auth/directory/"+p.ID+"/login", credentials{Username: "alice", Password: "wrong"}, nil, 401)
	f.call(t, "POST", "/api/auth/directory/"+p.ID+"/login", credentials{Username: "*)(uid=*)", Password: testPassword}, nil, 401)
	w := f.call(t, "POST", "/api/auth/directory/"+p.ID+"/login", credentials{Username: "alice", Password: testPassword}, nil, 200)
	cookie := findCookie(t, w, "wmi_session")
	me := decode[map[string]string](t, f.call(t, "GET", "/api/me", nil, cookie, 200))
	if me["role"] != "viewer" || !strings.HasPrefix(me["username"], "alice-") {
		t.Fatal(me)
	}
	f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/sync", nil, f.admin, 200)
	// Untrusted CA fails before a snapshot is applied; existing users stay active.
	p, s, err := f.m.provider(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.CA = ""
	if _, err = f.m.syncDirectory(context.Background(), p, s); err == nil {
		t.Fatal("untrusted LDAPS accepted")
	}
	f.call(t, "GET", "/api/me", nil, cookie, 200)
	if _, err = f.m.applyDirectorySnapshot(context.Background(), p, []directoryEntry{}); err != nil {
		t.Fatal(err)
	}
	f.call(t, "GET", "/api/me", nil, cookie, 401)
	// A full scan does not silently override an administrator's disabled state.
	p, s, err = f.m.provider(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.m.syncDirectory(context.Background(), p, s); err != nil {
		t.Fatal(err)
	}
	var status string
	f.m.DB.QueryRow(context.Background(), `SELECT status FROM users WHERE id=$1`, me["id"]).Scan(&status)
	if status != "disabled" {
		t.Fatal("sync re-enabled disabled user")
	}
	p.Directory.IDAttribute = "otherID"
	f.call(t, "PUT", "/api/authentication/providers/"+p.ID, providerInput{Provider: p}, f.admin, 409)
}
func TestActiveDirectoryDisabledFlag(t *testing.T) {
	p := Provider{Kind: "ad", Directory: DirectoryConfig{IDAttribute: "objectGUID", UserAttribute: "sAMAccountName"}}
	entry := ldap.NewEntry("cn=alice", map[string][]string{"objectGUID": {"immutable-guid"}, "sAMAccountName": {"alice"}, "userAccountControl": {"514"}})
	e, err := parseDirectoryEntry(p, entry)
	if err != nil || !e.Disabled {
		t.Fatal("disabled AD account accepted", err)
	}
	entry = ldap.NewEntry("cn=alice", map[string][]string{"objectGUID": {"immutable-guid"}, "sAMAccountName": {"alice"}})
	if _, err = parseDirectoryEntry(p, entry); err == nil {
		t.Fatal("missing AD flags accepted")
	}
}

func TestExplicitDirectoryLinkPreservesLocalIdentity(t *testing.T) {
	f := fixture(t)
	address, ca := ldapFixture(t)
	cfg := DirectoryConfig{BindDN: "cn=reader,dc=example,dc=org", BaseDN: "dc=example,dc=org", UserAttribute: "uid", IDAttribute: "entryUUID", Filter: "(objectClass=person)"}
	p := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers", providerInput{Provider: Provider{Name: "Linked directory", Kind: "ldap", Issuer: address, Enabled: true, Directory: cfg}, BindPassword: "search-password", CA: ca}, f.admin, 200))
	f.call(t, "POST", "/api/me/directory/"+p.ID+"/link", credentials{Username: "alice", Password: testPassword}, f.admin, 200)
	result := decode[map[string]string](t, f.call(t, "POST", "/api/auth/directory/"+p.ID+"/login", credentials{Username: "alice", Password: testPassword}, nil, 200))
	if result["id"] != f.id || result["role"] != "admin" {
		t.Fatal("directory login did not retain explicitly linked account", result)
	}
	if _, err := f.m.applyDirectorySnapshot(context.Background(), p, nil); err != nil {
		t.Fatal(err)
	}
	f.call(t, "GET", "/api/me", nil, f.admin, 200)
}
