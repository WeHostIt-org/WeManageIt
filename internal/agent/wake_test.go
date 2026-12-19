package agent

import (
	"bytes"
	"context"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

func TestWakeOnLAN(t *testing.T) {
	mac, err := checkWakeMAC("AA-bb-cc-00-11-22")
	if err != nil {
		t.Fatal(err)
	}
	p := magicPacket(mac)
	if len(p) != 102 || !bytes.Equal(p[:6], []byte{255, 255, 255, 255, 255, 255}) || !bytes.Equal(p[96:], mac) {
		t.Fatalf("packet % x", p)
	}
	for _, bad := range []string{"", "01:00:5e:00:00:01", "ff:ff:ff:ff:ff:ff", "00:00:00:00:00:00", "aa:bb:cc:dd:ee", "aa:bb:cc:dd:ee:ff:00:11", "x"} {
		if _, err := checkWakeMAC(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	nets := []netip.Prefix{netip.MustParsePrefix("192.168.1.20/24"), netip.MustParsePrefix("10.1.2.3/16"), netip.MustParsePrefix("203.0.113.5/24"),
		netip.MustParsePrefix("10.9.9.9/32"), netip.MustParsePrefix("192.168.1.21/24")}
	got := wakeTargets(nets)
	if !slices.Equal(got, []string{"192.168.1.255", "10.1.255.255", "255.255.255.255"}) {
		t.Fatalf("targets %v", got)
	}
	if got := wakeTargets([]netip.Prefix{netip.MustParsePrefix("203.0.113.5/24")}); len(got) != 0 {
		t.Fatalf("public network only: %v", got)
	}

	// Without -jump the agent refuses; with it, a bad body or MAC is refused
	// before anything is sent.
	sent := 0
	oldSend, oldNets := wakeSend, wakeNetworks
	defer func() { wakeSend, wakeNetworks = oldSend, oldNets }()
	wakeSend = func(context.Context, string, []byte) error { sent++; return nil }
	wakeNetworks = func() []netip.Prefix { return nets }
	off := &Client{}
	if err := off.wake(context.Background(), agentprotocol.Task{Kind: agentprotocol.WakeTask, Body: []byte(`{"mac":"aa:bb:cc:00:11:22"}`)}, nil); err == nil || !strings.Contains(err.Error(), "-jump") {
		t.Fatalf("without -jump: %v", err)
	}
	on := &Client{}
	on.config.Jump = true
	if err := on.wake(context.Background(), agentprotocol.Task{Kind: agentprotocol.WakeTask, Body: []byte(`{"mac":"ff:ff:ff:ff:ff:ff"}`)}, nil); err == nil {
		t.Fatal("broadcast MAC accepted")
	}
	wakeNetworks = func() []netip.Prefix { return nil }
	if err := on.wake(context.Background(), agentprotocol.Task{Kind: agentprotocol.WakeTask, Body: []byte(`{"mac":"aa:bb:cc:00:11:22"}`)}, nil); err == nil || !strings.Contains(err.Error(), "no private") {
		t.Fatalf("no network: %v", err)
	}
	if sent != 0 {
		t.Fatalf("sent %d", sent)
	}
}
