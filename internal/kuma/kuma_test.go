package kuma_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/kuma"
	"wemanageit/internal/kuma/kumafake"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestObjectKeys(t *testing.T) {
	o := kuma.Object{"retry_interval": 30.0, "ignoreTls": 1.0, "accepted_statuscodes_json": `["200-299"]`, "notificationIDList": map[string]any{"3": true}, "name": nil}
	if o.Int("retryInterval") != 30 || !o.Bool("ignore_tls") || o.Str("name") != "" || o.Has("name") {
		t.Fatalf("keys: %v %v %q", o.Int("retryInterval"), o.Bool("ignore_tls"), o.Str("name"))
	}
	var codes []string
	if !o.JSON(&codes, "accepted_statuscodes", "accepted_statuscodes_json") || codes[0] != "200-299" {
		t.Fatalf("codes %v", codes)
	}
	if !o.BoolOr(true, "active") || o.BoolOr(true, "ignoreTls") != true {
		t.Fatal("BoolOr")
	}
	if at, ok := kuma.ParseTime("2025-05-01 10:00:00.000"); !ok || at.Hour() != 10 {
		t.Fatalf("time %v", at)
	}
}

func TestParseBackup(t *testing.T) {
	inv, err := kuma.ParseBackup(fixture(t, "kuma1-backup.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Kuma's export (Backup.vue) has no proxyList.
	if inv.Version != "1.23.16" || inv.Source != "backup" || len(inv.Monitors) != 27 || len(inv.Notifications) != 20 || len(inv.Proxies) != 0 {
		t.Fatalf("inventory: %s %s %s", inv.Version, inv.Source, inv.Summary())
	}
	// Notification config is flattened under the bean.
	n := inv.Notifications[0]
	if n.Str("type") != "discord" || n.Str("discordWebhookUrl") == "" || !n.Bool("isDefault") || !n.Bool("active") || n.Str("name") != "Discord ops" {
		t.Fatalf("notification %v", n)
	}
	if !slices.ContainsFunc(inv.Notes, func(s string) bool { return strings.Contains(s, "proxies") }) {
		t.Errorf("no note about proxies: %v", inv.Notes)
	}
	// A backup that does carry a proxyList (uploadBackup reads one).
	withProxy, err := kuma.ParseBackup([]byte(`{"version":"1.23.16","notificationList":[],"monitorList":[{"id":1,"name":"A","type":"http","proxyId":1}],
		"proxyList":[{"id":1,"userId":1,"protocol":"http","host":"p","port":3128,"auth":false,"active":true,"default":false}]}`))
	if err != nil || len(withProxy.Proxies) != 1 || slices.ContainsFunc(withProxy.Notes, func(s string) bool { return strings.Contains(s, "proxies") }) {
		t.Errorf("proxyList: %v %+v", err, withProxy)
	}
	// Tags come from the monitors, once each.
	if len(inv.Tags) != 2 || inv.Tags[0].Str("name") != "Production" || inv.Tags[1].Str("color") != "#7C3AED" {
		t.Fatalf("tags %v", inv.Tags)
	}
	// The Docker host the container monitor names is listed.
	if len(inv.DockerHosts) != 1 || inv.DockerHosts[0].ID() != "1" {
		t.Fatalf("docker hosts %v", inv.DockerHosts)
	}
	if len(inv.Notes) == 0 {
		t.Fatal("no note about what a backup lacks")
	}
	for _, bad := range []string{"", "{", `{"hello":1}`, "[]"} {
		if _, err := kuma.ParseBackup([]byte(bad)); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func live(f *kumafake.Server) kuma.Live {
	return kuma.Live{Address: f.URL, Username: "admin", Password: "secret", HTTP: f.Client(), Wait: 5 * time.Second}
}

func TestLive(t *testing.T) {
	f := kumafake.New(fixture(t, "kuma2-live.json"))
	defer f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	l := live(f)
	l.HistoryDays = 7
	inv, err := l.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Source != "live" || inv.Version != "2.0.2" || len(inv.Monitors) != 10 || len(inv.Notifications) != 1 || len(inv.DockerHosts) != 1 || inv.APIKeys != 1 {
		t.Fatalf("inventory %s %s %s, %d docker hosts, %d keys", inv.Source, inv.Version, inv.Summary(), len(inv.DockerHosts), inv.APIKeys)
	}
	// monitorList comes keyed by ID and is read in ID order.
	if inv.Monitors[0].ID() != "1" || inv.Monitors[9].ID() != "10" {
		t.Fatalf("order %s … %s", inv.Monitors[0].ID(), inv.Monitors[9].ID())
	}
	if len(inv.RemoteBrowsers) != 1 || !strings.Contains(inv.RemoteBrowsers[0].Str("url"), "browserless") {
		t.Fatalf("remote browsers %v", inv.RemoteBrowsers)
	}
	// Tags from getTags, including one no monitor uses.
	if len(inv.Tags) != 2 {
		t.Fatalf("tags %v", inv.Tags)
	}
	// Maintenance carries its monitors and status pages.
	if len(inv.Maintenance) != 2 {
		t.Fatalf("maintenance %v", inv.Maintenance)
	}
	var mons, pages []string
	inv.Maintenance[0].JSON(&mons, "monitors")
	inv.Maintenance[1].JSON(&pages, "statusPages")
	if len(mons) != 1 || mons[0] != "1" || len(pages) != 1 || pages[0] != "1" {
		t.Fatalf("maintenance links %v %v", mons, pages)
	}
	// Status pages: settings, groups and the pinned incident.
	if len(inv.StatusPages) != 1 {
		t.Fatalf("pages %v", inv.StatusPages)
	}
	p := inv.StatusPages[0]
	if p.Config.Str("customCSS") == "" || len(p.Groups) != 2 || len(p.Groups[0].Monitors) != 2 || !p.Groups[0].Monitors[0].SendURL || p.Incident.Str("title") != "Slow API" ||
		len(p.Domains) != 1 || p.Domains[0] != "status.example.org" {
		t.Fatalf("page %+v", p)
	}
	// History over 7 days.
	if inv.HistoryDays != 7 || len(inv.Beats["1"]) != 3 || inv.Beats["1"][1].Status != 0 || inv.Beats["1"][0].Ping == nil || *inv.Beats["1"][0].Ping != 120 {
		t.Fatalf("beats %+v", inv.Beats)
	}
	if f.BeatPeriods["1"] != 7*24 {
		t.Fatalf("asked for %d hours", f.BeatPeriods["1"])
	}
	// Without history, no beats are asked for.
	f.BeatPeriods = map[string]int{}
	inv, err = live(f).Read(ctx)
	if err != nil || inv.Beats != nil || len(f.BeatPeriods) != 0 {
		t.Fatalf("history read without asking: %v %v", err, f.BeatPeriods)
	}
}

func TestLiveLogin(t *testing.T) {
	f := kumafake.New(fixture(t, "kuma2-live.json"))
	defer f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	bad := live(f)
	bad.Password = "wrong"
	if _, err := bad.Read(ctx); !errors.Is(err, kuma.ErrLogin) {
		t.Fatalf("bad password: %v", err)
	}
	f.Token = "123456"
	if _, err := live(f).Read(ctx); !errors.Is(err, kuma.ErrTwoFactor) {
		t.Fatalf("2FA required: %v", err)
	}
	wrong := live(f)
	wrong.Token = "000000"
	if _, err := wrong.Read(ctx); !errors.Is(err, kuma.ErrBadTwoFactor) {
		t.Fatalf("wrong 2FA: %v", err)
	}
	good := live(f)
	good.Token = "123456"
	if inv, err := good.Read(ctx); err != nil || len(inv.Monitors) != 10 {
		t.Fatalf("2FA login: %v", err)
	}
	if _, err := (kuma.Live{Address: f.URL}).Read(ctx); err == nil {
		t.Fatal("read without credentials")
	}
	over := live(f)
	over.HistoryDays = 366
	if _, err := over.Read(ctx); err == nil {
		t.Fatal("366 days of history allowed")
	}
}

func TestLiveUnreachable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// A closed port.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	if _, err := (kuma.Live{Address: "http://" + addr, Username: "a", Password: "b", Wait: 2 * time.Second}).Read(ctx); err == nil || !strings.Contains(err.Error(), "Could not connect") {
		t.Fatalf("closed port: %v", err)
	}
	// Something that is not Kuma.
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	if _, err := (kuma.Live{Address: plain.URL, Username: "a", Password: "b", Wait: 2 * time.Second}).Read(ctx); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("not Kuma: %v", err)
	}
	// A server that accepts the connection and never answers: the wait
	// bounds it.
	silent, _ := net.Listen("tcp", "127.0.0.1:0")
	defer silent.Close()
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	start := time.Now()
	if _, err := (kuma.Live{Address: "http://" + silent.Addr().String(), Username: "a", Password: "b", Wait: time.Second}).Read(ctx); err == nil {
		t.Fatal("silent server")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("took %s", time.Since(start))
	}
	for _, bad := range []string{"", "kuma.example.org", "ftp://kuma"} {
		if _, err := (kuma.Live{Address: bad, Username: "a", Password: "b"}).Read(ctx); err == nil {
			t.Errorf("address %q accepted", bad)
		}
	}
}

func TestMariaDBFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := (kuma.MariaDB{}).Read(ctx); err == nil {
		t.Fatal("no host accepted")
	}
	if _, err := (kuma.MariaDB{Host: "db", User: "kuma", Port: 70000}).Read(ctx); err == nil {
		t.Fatal("bad port accepted")
	}
	if _, err := (kuma.MariaDB{Host: "db", User: "kuma", HistoryDays: 400}).Read(ctx); err == nil {
		t.Fatal("400 days accepted")
	}
	// Nothing listens.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	_, err := (kuma.MariaDB{Host: "127.0.0.1", Port: port, User: "kuma", Password: "x", Timeout: 2 * time.Second}).Read(ctx)
	if err == nil || !strings.Contains(err.Error(), "Could not connect to MariaDB") {
		t.Fatalf("closed port: %v", err)
	}
	// A server that hangs up at once.
	hang, _ := net.Listen("tcp", "127.0.0.1:0")
	defer hang.Close()
	go func() {
		for {
			c, err := hang.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	_, err = (kuma.MariaDB{Host: "127.0.0.1", Port: hang.Addr().(*net.TCPAddr).Port, User: "kuma", Timeout: 2 * time.Second}).Read(ctx)
	if err == nil || !strings.Contains(err.Error(), "Could not connect to MariaDB") {
		t.Fatalf("hang-up: %v", err)
	}
}

// TestLiveV1 reads a Kuma that behaves as 1.23: the login answer comes
// before the lists, the status page list half a second later, and refusals
// are English text.
func TestLiveV1(t *testing.T) {
	f := kumafake.New(fixture(t, "kuma2-live.json"))
	f.V1 = true
	defer f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inv, err := live(f).Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Version != "2.0.2" || len(inv.Monitors) != 10 || len(inv.Notifications) != 1 || len(inv.StatusPages) != 1 || len(inv.Maintenance) != 2 {
		t.Fatalf("inventory %s %s, %d windows", inv.Version, inv.Summary(), len(inv.Maintenance))
	}
	bad := live(f)
	bad.Password = "wrong"
	if _, err := bad.Read(ctx); !errors.Is(err, kuma.ErrLogin) {
		t.Fatalf("bad password: %v", err)
	}
	f.Token = "123456"
	wrong := live(f)
	wrong.Token = "000000"
	if _, err := wrong.Read(ctx); !errors.Is(err, kuma.ErrBadTwoFactor) {
		t.Fatalf("wrong 2FA: %v", err)
	}
}
