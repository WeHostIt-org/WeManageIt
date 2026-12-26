package secretref_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/secretref"
	"wemanageit/internal/secretref/baotest"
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
		_, err := s.Set(ctx, r, value, true)
		_, _, read := s.Get(ctx, r)
		if err == nil || s.Secure() == nil || s.Drop(ctx, r) == nil || read == nil || !strings.Contains(read.Error(), "not https") {
			t.Errorf("%d: a value went without TLS: %v", i, read)
		}
		if i == 1 && authority.SignIn(ctx) == nil {
			t.Error("the credentials went out without TLS")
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

// TestCloudUndo: Core takes back only what it wrote itself, and never keeps
// its own value over one that somebody else created at the same moment.
func TestCloudUndo(t *testing.T) {
	ctx := context.Background()
	fake, azure, aws := clouds(t)
	const mine, theirs = "Vq7dTz4mRk9wXc2p", "Hn8vBs3jWe5yQa7t"
	for name, x := range map[string]struct {
		s      secretref.Store
		r      secretref.Ref
		change func(c *cloudtest.Cloud)
	}{
		"azure": {azure, ref(t, "azurekv://vault/undo"), func(c *cloudtest.Cloud) { c.Add("undo", cloudtest.AzureSecret{Value: theirs}) }},
		"aws": {aws, ref(t, "awssm://store/undo"), func(c *cloudtest.Cloud) {
			s := c.AWS["undo"]
			s.Versions["theirs"], s.Stages["AWSCURRENT"] = theirs, "theirs"
		}},
	} {
		wrote, err := x.s.Set(ctx, x.r, mine, true)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		fake.Set(x.change)
		if err = x.s.Undo(ctx, x.r, wrote); !errors.Is(err, secretref.ErrChanged) {
			t.Errorf("%s: %v", name, err)
		}
		if v, _, _ := x.s.Get(ctx, x.r); v != theirs {
			t.Errorf("%s: somebody else's value is gone", name)
		}
		if x.s.Undo(ctx, x.r, secretref.Meta{}) == nil {
			t.Errorf("%s: an unknown version was taken back", name)
		}
		other := x.r
		other.Path = "undo2"
		if wrote, err = x.s.Set(ctx, other, mine, true); err != nil || x.s.Undo(ctx, other, wrote) != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, _, err = x.s.Get(ctx, other); err == nil {
			t.Errorf("%s: Core's own value stays", name)
		}
	}

	// Somebody creates the secret between Core's look and its write.
	race := ref(t, "azurekv://vault/race")
	first := func(c *cloudtest.Cloud) {
		c.Add("race", cloudtest.AzureSecret{Value: theirs, ContentType: "text/plain"})
	}
	fake.Set(func(c *cloudtest.Cloud) { c.Before = first })
	if _, err := azure.Set(ctx, race, mine, true); !errors.Is(err, secretref.ErrTaken) {
		t.Errorf("somebody else's secret was written over: %v", err)
	}
	fake.Set(func(c *cloudtest.Cloud) {
		s := c.Azure["race"]
		if s.Value != theirs || s.ContentType != "text/plain" || len(s.Old) != 2 || s.Old[1].Value != mine || !s.Old[1].Off {
			t.Error("theirs is not the current version, or Core's is still enabled")
		}
		delete(c.Azure, "race")
		// Or right after it.
		c.After = first
	})
	if _, err := azure.Set(ctx, race, mine, true); !errors.Is(err, secretref.ErrTaken) {
		t.Errorf("a secret two people created at once is Core's: %v", err)
	}
	fake.Set(func(c *cloudtest.Cloud) {
		if s := c.Azure["race"]; s.Value != theirs || len(s.Old) != 1 || !s.Old[0].Off {
			t.Error("Core changed a value that was current")
		}
		delete(c.Azure, "race")
		// Theirs keeps its dates, and what cannot be put right is said.
		c.Before = func(c *cloudtest.Cloud) {
			c.Add("race", cloudtest.AzureSecret{Value: theirs, NotBefore: 1700000000, Expires: 1900000000})
			c.NoPatch = true
		}
	})
	_, err := azure.Set(ctx, race, mine, true)
	if !errors.Is(err, secretref.ErrTaken) || !strings.Contains(err.Error(), "can still be read there in version") || !strings.Contains(err.Error(), "rotate it") {
		t.Errorf("Core's version is still enabled: %v", err)
	}
	fake.Set(func(c *cloudtest.Cloud) {
		if s := c.Azure["race"]; s.Value != theirs || s.NotBefore != 1700000000 || s.Expires != 1900000000 {
			t.Errorf("theirs lost its dates: %d %d", s.NotBefore, s.Expires)
		}
		delete(c.Azure, "race")
		c.NoPatch = false
		c.Before = func(c *cloudtest.Cloud) {
			first(c)
			c.After = func(c *cloudtest.Cloud) { c.NoPut = true }
		}
	})
	if _, err = azure.Set(ctx, race, mine, true); !errors.Is(err, secretref.ErrTaken) || !strings.Contains(err.Error(), "is still the current value of their secret") || !strings.Contains(err.Error(), "rotate it") || strings.Contains(err.Error(), mine) {
		t.Errorf("Core's value is still current: %v", err)
	}
	fake.Set(func(c *cloudtest.Cloud) {
		if c.Azure["race"].Value != mine {
			t.Error("the case is not what the message says")
		}
		delete(c.Azure, "race")
		// Without the right to list versions Core could not tell, so it does
		// not write.
		c.NoPut, c.NoList, c.Requests = false, true, nil
	})
	if _, err = azure.Set(ctx, race, mine, true); err == nil || !strings.Contains(err.Error(), "List permission") {
		t.Errorf("%v", err)
	}
	fake.Set(func(c *cloudtest.Cloud) {
		if _, ok := c.Azure["race"]; ok || slices.ContainsFunc(c.Requests, func(r string) bool { return strings.HasPrefix(r, "PUT") }) {
			t.Errorf("it was written: %v", c.Requests)
		}
		// The right is taken away between the two looks.
		c.NoList = false
		c.After = func(c *cloudtest.Cloud) { c.NoList = true }
	})
	var left *secretref.Left
	if _, err = azure.Set(ctx, race, mine, true); !errors.As(err, &left) || !strings.Contains(err.Error(), "azurekv://vault/race") {
		t.Errorf("a copy is left and nobody is told: %v", err)
	}
}

// TestCloudUnheard: a write whose answer is lost is looked up, and taken
// back if it landed. What cannot be taken back is reported.
func TestCloudUnheard(t *testing.T) {
	ctx := context.Background()
	backoff := secretref.Backoff
	secretref.Backoff = []time.Duration{time.Millisecond}
	defer func() { secretref.Backoff = backoff }()
	const mine, theirs = "Vq7dTz4mRk9wXc2p", "Hn8vBs3jWe5yQa7t"
	fake, azure, aws := clouds(t)
	bao := baotest.NewReady("root")
	defer bao.Close()
	bao.Put("secret/web", map[string]any{"other": "stays"})
	vault, err := secretref.NewClient(secretref.Backend{ID: "b1", Name: "bao", Address: "https://bao.example.com:8200", Credential: "root"}, bao.Client())
	if err != nil {
		t.Fatal(err)
	}
	fake.Set(func(c *cloudtest.Cloud) {
		c.AWS["fields"] = &cloudtest.AWSSecret{Versions: map[string]string{"v1": `{"port":1}`}, Stages: map[string]string{"AWSCURRENT": "v1"}}
	})
	for name, x := range map[string]struct {
		s secretref.Store
		r string
	}{"azure": {azure, "azurekv://vault/a"}, "aws": {aws, "awssm://store/a"}, "aws field": {aws, "awssm://store/fields#token"}, "vault": {vault, "bao://secret/web#token"}} {
		fake.Set(func(c *cloudtest.Cloud) { c.Lose = true })
		bao.Set(func(b *baotest.Bao) { b.Lose = true })
		_, err := x.s.Set(ctx, ref(t, x.r), mine, true)
		var left *secretref.Left
		if err == nil || errors.As(err, &left) || errors.Is(err, secretref.ErrTaken) || strings.Contains(err.Error(), mine) {
			t.Errorf("%s: %v", name, err)
		}
		if v, _, err := x.s.Get(ctx, ref(t, x.r)); err == nil {
			t.Errorf("%s: a copy is left: %d characters", name, len(v))
		}
	}
	bao.Set(func(b *baotest.Bao) {
		if b.Secrets["secret/web"]["other"] != "stays" {
			t.Error("the key next to it is gone")
		}
	})
	// Somebody else writes right after.
	fake.Set(func(c *cloudtest.Cloud) {
		c.Lose, c.After = true, func(c *cloudtest.Cloud) { c.Add("both", cloudtest.AzureSecret{Value: theirs}) }
	})
	if _, err = azure.Set(ctx, ref(t, "azurekv://vault/both"), mine, true); !errors.Is(err, secretref.ErrTaken) || !strings.Contains(err.Error(), "earlier version") {
		t.Error(err)
	}
	// The service answers nothing any more.
	for i, r := range []string{"azurekv://vault/lost", "awssm://store/lost"} {
		fake.Set(func(c *cloudtest.Cloud) { c.Lose, c.Broken, c.Refuse = true, true, 0 })
		_, err := []secretref.Store{azure, aws}[i].Set(ctx, ref(t, r), mine, true)
		var left *secretref.Left
		if !errors.As(err, &left) || !strings.Contains(err.Error(), r) || strings.Contains(err.Error(), mine) {
			t.Errorf("%s: %v", r, err)
		}
	}
}
