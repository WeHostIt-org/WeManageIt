package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/snmp"
	"wemanageit/internal/snmp/snmptest"
)

// The collection settings have the agent read a device on schedule, only
// with -uptime, and Read Now answers with one reading. (WMI-1651)
func TestSNMPDevices(t *testing.T) {
	dev := snmptest.Start(t, "ops", snmptest.Switch())
	d := snmp.Device{ID: "d1", Address: dev.Address, Config: snmp.Config{Version: "2c", Community: "ops"}, Groups: []string{"interfaces", "ups"}, Interval: 10}
	body, _ := json.Marshal(map[string]any{"logs": "off", "snmp": []snmp.Device{d}})
	cfg, err := parseObserveConfig(body)
	if err != nil || !cfg.active() || len(cfg.SNMP) != 1 {
		t.Fatalf("%+v, %v", cfg, err)
	}
	if _, err := parseObserveConfig([]byte(`{"logs":"off","snmp":[{"address":"x","version":"2c","interval":60}]}`)); err == nil {
		t.Fatal("a device with nothing to read was accepted")
	}
	c := &Client{config: Config{Uptime: true}}
	o := &observer{c: c, wake: make(chan struct{}, 1), now: time.Now}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); o.snmpLoop(ctx, cfg.SNMP[0]) }()
	var got agentprotocol.ScrapeResult
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && got.Job == ""; time.Sleep(20 * time.Millisecond) {
		if tel, _ := o.buf.take(1 << 20); tel != nil && len(tel.Scrapes) > 0 {
			got = tel.Scrapes[0]
		}
	}
	cancel()
	<-done
	if got.Job != "snmp:d1" || got.Error != "" || !strings.Contains(got.Text, `snmp_interface_up{interface="Gi1/0/2"} 0`) || len(got.Notes) != 1 {
		t.Fatalf("%+v", got)
	}

	raw, _ := json.Marshal(d)
	task := agentprotocol.Task{Kind: agentprotocol.SNMPReadTask, Body: raw}
	if err := (&Client{}).snmpRead(context.Background(), task, nil); err == nil || !strings.Contains(err.Error(), "-uptime") {
		t.Fatalf("read without -uptime: %v", err)
	}
	for _, address := range []string{"169.254.169.254", "224.0.0.1", "255.255.255.255", "0.0.0.0"} {
		d.Address = address
		raw, _ := json.Marshal(d)
		if err := c.snmpRead(context.Background(), agentprotocol.Task{Body: raw}, nil); err == nil || !strings.Contains(err.Error(), "not a device's") {
			t.Errorf("%s: %v", address, err)
		}
	}
	if agentprotocol.PersonalRefuses(task) == nil {
		t.Error("a workstation's agent would read devices")
	}
}

// Read Now goes from Core through the agent to the device and back.
func TestSNMPReadThroughAgent(t *testing.T) {
	dev := snmptest.Start(t, "ops", snmptest.Switch())
	ctx, core, client, _ := startAgent(t, func(c *Client, _ *agents.Module) { c.config.Uptime = true })
	d := snmp.Device{ID: "d1", Address: dev.Address, Config: snmp.Config{Version: "2c", Community: "ops"}, Groups: []string{"system"}, Interval: 10}
	r, err := core.ReadSNMP(ctx, client.identity.ID, d)
	if err != nil || !strings.Contains(r.Text, `name="core-switch"`) {
		t.Fatalf("%+v, %v", r, err)
	}
	dev.Community("other")
	if _, err = core.ReadSNMP(ctx, client.identity.ID, d); err == nil || !strings.Contains(err.Error(), "no answer from SNMP agent") {
		t.Fatalf("a device that does not answer: %v", err)
	}
}
