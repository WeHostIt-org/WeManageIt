package secretref_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/secretref"
	"wemanageit/internal/secretref/cloudtest"
)

const (
	clientSecret = "azure-client-secret-1"
	accessKey    = "AKIAEXAMPLE"
)

func clouds(t *testing.T) (*cloudtest.Cloud, *secretref.Cloud, *secretref.Cloud) {
	fake := cloudtest.New(clientSecret, accessKey)
	t.Cleanup(fake.Close)
	return fake, &secretref.Cloud{Name: "vault", Kind: secretref.Azure, VaultURL: "https://vault.example.com/", Tenant: "t", ClientID: "c", Credential: clientSecret, HTTP: fake.Client()},
		&secretref.Cloud{Name: "store", Kind: secretref.AWS, Region: "eu-west-1", AccessKey: accessKey, Credential: "k", HTTP: fake.Client()}
}

func ref(t *testing.T, s string) secretref.Ref {
	t.Helper()
	r, err := secretref.Parse(s)
	if err != nil || r.String() != s {
		t.Fatalf("%s: %v %q", s, err, r.String())
	}
	return r
}

func TestCloudReferences(t *testing.T) {
	if r := ref(t, "azurekv://main/db-password"); r.Backend() != "main" || r.Key != "" {
		t.Errorf("%+v", r)
	}
	if r := ref(t, "awssm://main/prod/db#password"); r.Path != "prod/db" || r.Key != "password" {
		t.Errorf("%+v", r)
	}
	ref(t, "awssm://main/prod/db")
	ref(t, "bao://secret/web/db#password")
	for _, s := range []string{"azurekv://main", "azurekv://main/", "azurekv://main/a/b", "azurekv://main/a_b", "azurekv://main/a#b", "azurekv://Main/a", "awssm://main/a/../b", "awssm://main/a//b", "awssm://main/a#", "awssm://main/a?x", "awssm:///a"} {
		if _, err := secretref.Parse(s); err == nil || !secretref.Is(s) {
			t.Errorf("%s was taken", s)
		}
	}
	// What a deployment tool writes for an account is not a reference.
	if secretref.Is("aws://123456789012/eu-west-1") {
		t.Error("an address was taken for a reference")
	}
}

// TestCloudStores is creating, changing, reading and deleting in either
// service, without losing what is next to the value.
func TestCloudStores(t *testing.T) {
	ctx := context.Background()
	fake, azure, aws := clouds(t)
	for name, x := range map[string]struct {
		s secretref.Store
		r secretref.Ref
	}{"azure": {azure, ref(t, "azurekv://vault/web-db")}, "aws": {aws, ref(t, "awssm://store/web/db")}, "aws field": {aws, ref(t, "awssm://store/web/app#token")}} {
		s, r := x.s, x.r
		if _, err := s.Set(ctx, r, "one", false); err == nil {
			t.Errorf("%s: a secret that does not exist was changed", name)
		}
		if _, err := s.Set(ctx, r, "one", true); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := s.Set(ctx, r, "two", true); !errors.Is(err, secretref.ErrTaken) {
			t.Errorf("%s: it was overwritten: %v", name, err)
		}
		if _, err := s.Set(ctx, r, "t<w>o & \"3\"", false); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if v, meta, err := s.Get(ctx, r); err != nil || v != "t<w>o & \"3\"" || meta.UpdatedAt.IsZero() {
			t.Errorf("%s: %q %v %v", name, v, meta, err)
		}
		if err := s.Drop(ctx, r); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, _, err := s.Get(ctx, r); err == nil {
			t.Errorf("%s: it is still there", name)
		}
		// A deleted name is kept for a while; the message says so.
		if _, err := s.Set(ctx, r, "three", true); err == nil || !strings.Contains(err.Error(), "delet") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, r := range []string{"azurekv://vault/never", "awssm://store/never", "awssm://store/never#x"} {
		s := secretref.Store(azure)
		if strings.HasPrefix(r, "awssm") {
			s = aws
		}
		if err := s.Drop(ctx, ref(t, r)); err != nil {
			t.Errorf("%s, which is gone already: %v", r, err)
		}
	}
	// What is next to the value stays.
	fake.Set(func(c *cloudtest.Cloud) {
		c.Azure["tagged"] = cloudtest.AzureSecret{Value: "a", ContentType: "text/plain", Tags: map[string]string{"team": "web"}}
		c.Azure["cert"] = cloudtest.AzureSecret{Value: "a", Managed: true}
		c.AWS["fields"] = &cloudtest.AWSSecret{Versions: map[string]string{"v1": `{"port":5432,"big":12345678901234567890,"password":"old"}`}, Stages: map[string]string{"AWSCURRENT": "v1"}}
		c.AWS["text"] = &cloudtest.AWSSecret{Versions: map[string]string{"v1": "plain"}, Stages: map[string]string{"AWSCURRENT": "v1"}}
	})
	if _, err := azure.Set(ctx, ref(t, "azurekv://vault/tagged"), "b", false); err != nil {
		t.Fatal(err)
	}
	if _, err := azure.Set(ctx, ref(t, "azurekv://vault/cert"), "b", false); err == nil {
		t.Error("a certificate's secret was changed")
	}
	password := ref(t, "awssm://store/fields#password")
	if _, err := aws.Set(ctx, password, "new", false); err != nil {
		t.Fatal(err)
	}
	if _, err := aws.Set(ctx, ref(t, "awssm://store/text#a"), "b", true); err == nil {
		t.Error("a field was added to plain text")
	}
	fake.Set(func(c *cloudtest.Cloud) {
		if s := c.Azure["tagged"]; s.Value != "b" || s.ContentType != "text/plain" || s.Tags["team"] != "web" {
			t.Errorf("%+v", s)
		}
		s := c.AWS["fields"]
		if s.Current() != `{"big":12345678901234567890,"password":"new","port":5432}` {
			t.Error(s.Current())
		}
		if got := slices.Sorted(maps.Keys(s.Stages)); !slices.Equal(got, []string{"AWSCURRENT", "AWSPREVIOUS"}) {
			t.Errorf("stages %v", got)
		}
		// Somebody else writes between Core's reading and its change.
		c.Before = func(c *cloudtest.Cloud) {
			s := c.AWS["fields"]
			s.Versions["theirs"], s.Stages["AWSCURRENT"] = `{"password":"theirs","port":1}`, "theirs"
		}
	})
	if _, err := aws.Set(ctx, password, "late", false); err == nil || !strings.Contains(err.Error(), "changed in the meantime") {
		t.Errorf("somebody else's change was lost: %v", err)
	}
	if v, _, _ := aws.Get(ctx, password); v != "theirs" {
		t.Errorf("the field is %q", v)
	}
	if err := aws.Drop(ctx, password); err != nil {
		t.Fatal(err)
	}
	if v, _, err := aws.Get(ctx, ref(t, "awssm://store/fields")); err != nil || v != `{"port":1}` {
		t.Errorf("%q %v", v, err)
	}
}

// TestCloudClosed: no value over http, and no answer of a service repeated.
func TestCloudClosed(t *testing.T) {
	ctx := context.Background()
	fake, azure, aws := clouds(t)
	const value = "Vq7dTz4mRk9wXc2p"
	kv, sm := ref(t, "azurekv://vault/a"), ref(t, "awssm://store/a")
	fake.Set(func(c *cloudtest.Cloud) { c.Refuse = 400 })
	for name, try := range map[string]func() error{
		"azure": func() error { _, err := azure.Set(ctx, kv, value, true); return err },
		"aws":   func() error { _, err := aws.Set(ctx, sm, value, true); return err },
	} {
		if err := try(); err == nil || strings.Contains(err.Error(), value) || strings.Contains(err.Error(), clientSecret) {
			t.Errorf("%s: %v", name, err)
		}
	}
	fake.Set(func(c *cloudtest.Cloud) { c.Refuse, c.Requests = 0, nil })
	plain, authority, endpoint := *azure, *azure, *aws
	plain.VaultURL, authority.Authority, endpoint.Endpoint = "http://vault.example.com", "http://login.example.com", "http://aws.example.com"
	for i, s := range []secretref.Store{&plain, &authority, &endpoint} {
		r := kv
		if i == 2 {
			r = sm
		}
		if _, err := s.Set(ctx, r, value, true); err == nil || s.Secure() == nil || s.Drop(ctx, r) == nil {
			t.Errorf("%d: a value went out without TLS", i)
		}
	}
	fake.Set(func(c *cloudtest.Cloud) {
		if len(c.Requests) != 0 {
			t.Errorf("requests %v", c.Requests)
		}
	})
	wrong := *aws
	wrong.AccessKey = "OTHER"
	if _, _, err := wrong.Get(ctx, sm); err == nil || !strings.Contains(err.Error(), "UnrecognizedClientException") {
		t.Errorf("%v", err)
	}
}
