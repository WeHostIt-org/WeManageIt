package snmp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
)

func text(s string) func() *ber.Packet {
	return func() *ber.Packet {
		return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, s, "")
	}
}
func number(n int64) func() *ber.Packet { return func() *ber.Packet { return snmpInt(n) } }
func counter(tag ber.Tag, n uint64) func() *ber.Packet {
	return func() *ber.Packet { return snmpTestUint(tag, n) }
}
func oid(s string) func() *ber.Packet {
	return func() *ber.Packet {
		return ber.NewOID(ber.ClassUniversal, ber.TypePrimitive, ber.TagObjectIdentifier, s, "")
	}
}

// deviceValues is a switch, a host, a UPS and a printer in one.
func deviceValues() map[string]func() *ber.Packet {
	const sys, ifs, ifx, hr = "1.3.6.1.2.1.1.", "1.3.6.1.2.1.2.2.1.", "1.3.6.1.2.1.31.1.1.1.", "1.3.6.1.2.1.25."
	const ups, prt = "1.3.6.1.2.1.33.1.", "1.3.6.1.2.1.43."
	v := map[string]func() *ber.Packet{
		sys + "1.0": text("Switch \"OS\"\r\n15.2"), sys + "3.0": counter(3, 123456), sys + "5.0": text("core"),
		// Two interfaces share a name; the second has only 32-bit counters
		// and no speed above what 32 bits hold.
		ifs + "2.1": text("GigabitEthernet1"), ifs + "2.2": text("Port"), ifs + "2.3": text("Port"),
		ifs + "5.1": counter(2, 1000000000), ifs + "5.2": counter(2, 100000000),
		ifs + "7.1": number(1), ifs + "7.2": number(1), ifs + "8.1": number(1), ifs + "8.2": number(2),
		ifs + "10.1": counter(1, 7), ifs + "10.2": counter(1, 4294967295), ifs + "14.2": counter(1, 14), ifs + "19.2": counter(1, 3),
		ifx + "1.1": text("Gi1"), ifx + "6.1": counter(6, 912004118220000), ifx + "15.1": counter(2, 10000), ifx + "18.1": text("Uplink"),
		hr + "3.3.1.2.196608": number(23), hr + "3.3.1.2.196609": number(41),
		hr + "2.3.1.2.1": oid("1.3.6.1.2.1.25.2.1.2"), hr + "2.3.1.3.1": text("Physical memory"), hr + "2.3.1.4.1": number(1024), hr + "2.3.1.5.1": number(2048), hr + "2.3.1.6.1": number(1024),
		// More blocks than a signed 32-bit number holds, which agents send
		// as a negative one, and a slot without a disk.
		hr + "2.3.1.2.31": oid("1.3.6.1.2.1.25.2.1.4"), hr + "2.3.1.3.31": text("/srv"), hr + "2.3.1.4.31": number(4096), hr + "2.3.1.5.31": number(-1), hr + "2.3.1.6.31": number(10),
		hr + "2.3.1.2.32": oid("1.3.6.1.2.1.25.2.1.5"), hr + "2.3.1.3.32": text("/empty"), hr + "2.3.1.4.32": number(4096), hr + "2.3.1.5.32": number(0), hr + "2.3.1.6.32": number(0),
		ups + "1.1.0": text("Eaton"), ups + "1.2.0": text("5PX"), ups + "2.3.0": number(42), ups + "2.4.0": number(97), ups + "2.5.0": number(273), ups + "4.1.0": number(5), ups + "4.4.1.5.1": number(31), ups + "3.3.1.3.1": number(121), ups + "6.1.0": counter(2, 2),
		prt + "10.2.1.4.1.1": counter(1, 18204),
		prt + "11.1.1.6.1.1": text("Black"), prt + "11.1.1.8.1.1": number(3000), prt + "11.1.1.9.1.1": number(1000),
		prt + "11.1.1.6.1.2": text("Waste"), prt + "11.1.1.8.1.2": number(-2), prt + "11.1.1.9.1.2": number(-3),
		prt + "8.2.1.9.1.1": number(500), prt + "8.2.1.10.1.1": number(250), prt + "8.2.1.13.1.1": text("Tray 1"),
		"1.3.6.1.4.1.9.1.0": number(41), "1.3.6.1.4.1.9.2.1.5": text("21.5"), "1.3.6.1.4.1.9.2.1.6": number(-3), "1.3.6.1.4.1.9.3.0": text("fine"),
	}
	return v
}

func testClient(t *testing.T, a *snmpTestAgent) net.Conn {
	t.Helper()
	conn, err := net.Dial("udp", fmt.Sprintf("127.0.0.1:%d", snmpTestServer(t, a)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func collect(t *testing.T, a *snmpTestAgent, d Device) (Reading, error) {
	t.Helper()
	old := snmpResend
	snmpResend = 2 * time.Second
	defer func() { snmpResend = old }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d.Address, d.Interval = "127.0.0.1", 60
	if err := d.Check(); err != nil {
		t.Fatal(err)
	}
	return Collect(ctx, testClient(t, a), d)
}

func has(t *testing.T, r Reading, lines ...string) {
	t.Helper()
	got := strings.Split(r.Text, "\n")
	for _, l := range lines {
		if !slices.Contains(got, l) {
			t.Errorf("no line %s in\n%s", l, r.Text)
		}
	}
}

// TestCollect reads a whole device with every version. (WMI-1651)
func TestCollect(t *testing.T) {
	user := &Config{Version: "3", Username: "wmi", AuthProtocol: "sha256", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "privpass1"}
	own := []OID{{OID: ".1.3.6.1.4.1.9.1.0", Metric: "room_celsius"}, {OID: "1.3.6.1.4.1.9.2.1", Metric: "probe_celsius"},
		{OID: "1.3.6.1.4.1.9.3.0", Metric: "words"}, {OID: "1.3.6.1.4.1.9.4", Metric: "nothing"}}
	for _, c := range []Config{{Version: "1", Community: "ops"}, {Version: "2c", Community: "ops"}, *user} {
		t.Run(c.Version, func(t *testing.T) {
			a := &snmpTestAgent{community: "ops", engineID: []byte{0x80, 0, 1, 2, 3}, users: map[string]*Config{"wmi": user}, values: deviceValues(), maxRepeat: 10}
			r, err := collect(t, a, Device{Config: c, Groups: Groups, OIDs: own})
			if err != nil {
				t.Fatal(err)
			}
			has(t, r, "snmp_uptime_seconds 1234.56", `snmp_device_info{name="core",description="Switch \"OS\" 15.2"} 1`,
				`snmp_interface_receive_bytes_total{interface="Port (2)"} 4294967295`,
				`snmp_interface_up{interface="Port (2)"} 0`, `snmp_interface_admin_up{interface="Port (2)"} 1`,
				`snmp_interface_errors_total{interface="Port (2)",direction="in"} 14`, `snmp_interface_discards_total{interface="Port (2)",direction="out"} 3`,
				`snmp_interface_speed_bits_per_second{interface="Port (2)"} 100000000`,
				`snmp_processor_load_percent{processor="1"} 23`, `snmp_processor_load_percent{processor="2"} 41`,
				`snmp_memory_size_bytes{memory="Physical memory"} 2097152`, `snmp_memory_used_bytes{memory="Physical memory"} 1048576`,
				`snmp_storage_size_bytes{storage="/srv"} 17592186040320`,
				"snmp_ups_on_battery 1", "snmp_ups_charge_percent 97", "snmp_ups_runtime_seconds 2520", `snmp_ups_load_percent{output="1"} 31`, "snmp_ups_alarms 2",
				"snmp_printer_pages_total 18204", `snmp_printer_supply_percent{supply="Black"} 33.3`, `snmp_printer_tray_percent{tray="Tray 1"} 50`,
				"room_celsius 41", `probe_celsius{index="5"} 21.5`, `probe_celsius{index="6"} -3`)
			if c.Version == "1" {
				// No 64-bit counters, and so no names from their table.
				has(t, r, `snmp_interface_receive_bytes_total{interface="GigabitEthernet1"} 7`)
			} else {
				has(t, r, `snmp_interface_receive_bytes_total{interface="Gi1"} 912004118220000`, `snmp_interface_speed_bits_per_second{interface="Gi1"} 10000000000`,
					`snmp_interface_info{interface="Gi1",description="GigabitEthernet1",alias="Uplink"} 1`)
			}
			for _, no := range []string{"Waste", "/empty", "words"} {
				if strings.Contains(r.Text, no) {
					t.Errorf("%s was kept:\n%s", no, r.Text)
				}
			}
			if want := []string{"words has text at 1.3.6.1.4.1.9.3.0, not a number", "nothing: the device has nothing at 1.3.6.1.4.1.9.4"}; !slices.Equal(r.Notes, want) {
				t.Errorf("notes %q, want %q", r.Notes, want)
			}
		})
	}
}

// TestCollectFallbacks reads APC's and Cisco's own tables, and says what a
// device lacks.
func TestCollectFallbacks(t *testing.T) {
	const apc, cisco = "1.3.6.1.4.1.318.1.1.1.", "1.3.6.1.4.1.9.9."
	a := &snmpTestAgent{community: "public", values: map[string]func() *ber.Packet{
		"1.3.6.1.2.1.1.3.0": counter(3, 100),
		apc + "1.1.1.0":     text("Smart-UPS"), apc + "2.2.1.0": counter(2, 100), apc + "2.2.3.0": counter(3, 180000), apc + "4.1.1.0": number(2), apc + "4.2.3.0": counter(2, 12),
		cisco + "109.1.1.1.1.7.1": counter(2, 9), cisco + "48.1.1.1.2.1": text("Processor"), cisco + "48.1.1.1.5.1": counter(2, 300), cisco + "48.1.1.1.6.1": counter(2, 700),
	}}
	r, err := collect(t, a, Device{Config: Config{Version: "2c"}, Groups: Groups})
	if err != nil {
		t.Fatal(err)
	}
	has(t, r, `snmp_ups_info{manufacturer="APC",model="Smart-UPS"} 1`, "snmp_ups_on_battery 0", "snmp_ups_charge_percent 100", "snmp_ups_runtime_seconds 1800", `snmp_ups_load_percent{output="1"} 12`,
		`snmp_processor_load_percent{processor="1"} 9`, `snmp_memory_size_bytes{memory="Processor"} 1000`, `snmp_memory_used_bytes{memory="Processor"} 300`)
	if want := []string{"The device has no interface values", "The device has no printer supply values"}; !slices.Equal(r.Notes, want) {
		t.Errorf("notes %q, want %q", r.Notes, want)
	}
}

// TestWalkEnds stops at a device that repeats itself, and at the limit.
func TestWalkEnds(t *testing.T) {
	a := &snmpTestAgent{community: "public", stuck: true, values: deviceValues()}
	_, err := New(testClient(t, a), Config{Version: "2c"}).Walk(context.Background(), "1.3.6.1.2.1.1", 100)
	if err == nil || !strings.Contains(err.Error(), "repeats itself") {
		t.Fatalf("a walk in circles: %v", err)
	}
	b := &snmpTestAgent{community: "public", values: deviceValues()}
	vars, err := New(testClient(t, b), Config{Version: "2c"}).Walk(context.Background(), "1.3.6.1.2.1", 5)
	if err != nil || len(vars) != 5 {
		t.Fatalf("a limited walk: %d values, %v", len(vars), err)
	}
}

func TestDeviceCheck(t *testing.T) {
	good := func() Device {
		return Device{Address: "sw1.example.com", Config: Config{Version: "2c"}, Groups: []string{"ups", "system", "ups"}, Interval: 60}
	}
	d := good()
	if err := d.Check(); err != nil || d.Address != "sw1.example.com:161" || !slices.Equal(d.Groups, []string{"system", "ups"}) {
		t.Fatalf("%+v, %v", d, err)
	}
	for want, change := range map[string]func(*Device){
		"address":           func(d *Device) { d.Address = "http://x/" },
		"the port":          func(d *Device) { d.Address = "x:99999" },
		"version":           func(d *Device) { d.Version = "" },
		"username":          func(d *Device) { d.Version = "3" },
		"choose something":  func(d *Device) { d.Groups = nil },
		"groups":            func(d *Device) { d.Groups = []string{"fridge"} },
		"not a numeric":     func(d *Device) { d.OIDs = []OID{{OID: "sysName", Metric: "x"}} },
		"not a metric name": func(d *Device) { d.OIDs = []OID{{OID: "1.3.6", Metric: "a b"}} },
		"used twice":        func(d *Device) { d.OIDs = []OID{{OID: "1.3.6", Metric: "a"}, {OID: "1.3.7", Metric: "a"}} },
		"gauge or counter":  func(d *Device) { d.OIDs = []OID{{OID: "1.3.6", Metric: "a", Type: "sum"}} },
		"interval":          func(d *Device) { d.Interval = 1 },
	} {
		d := good()
		change(&d)
		if err := d.Check(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error with %q, got %v", want, err)
		}
	}
	for in, want := range map[string]string{"10.0.0.2": "10.0.0.2:161", "fd00::2": "[fd00::2]:161", "[fd00::2]:1161": "[fd00::2]:1161", "ups:1161": "ups:1161"} {
		if got, err := ParseAddress(in); err != nil || got != want {
			t.Errorf("ParseAddress(%q) = %q, %v", in, got, err)
		}
	}
}

// TestSilentDevice is an error, not an empty reading.
func TestSilentDevice(t *testing.T) {
	old := snmpResend
	snmpResend = 50 * time.Millisecond
	defer func() { snmpResend = old }()
	a := &snmpTestAgent{community: "secret", values: deviceValues()}
	_, err := Collect(context.Background(), testClient(t, a), Device{Config: Config{Version: "2c"}, Groups: Groups})
	if err == nil || !strings.Contains(err.Error(), "no answer") {
		t.Fatalf("got %v", err)
	}
}

// TestRealDevice reads the device at SNMP_TEST_ADDRESS, such as a Net-SNMP
// snmpd, as the user wmi with the passwords authpass1 and privpass1, or
// with the community public.
func TestRealDevice(t *testing.T) {
	address := os.Getenv("SNMP_TEST_ADDRESS")
	if address == "" {
		t.Skip("SNMP_TEST_ADDRESS is not set")
	}
	for _, c := range []Config{{Version: "1"}, {Version: "2c"}, {Version: "3", Username: "wmi", AuthProtocol: "sha256", AuthKey: "authpass1", PrivProtocol: "aes", PrivKey: "privpass1"}} {
		conn, err := net.Dial("udp", address)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		start := time.Now()
		r, err := Collect(ctx, conn, Device{Config: c, Groups: Groups})
		if err != nil {
			t.Fatal(errors.Join(errors.New("version "+c.Version), err))
		}
		for _, want := range []string{"snmp_uptime_seconds ", `snmp_interface_receive_bytes_total{interface="lo"} `, "snmp_memory_size_bytes{"} {
			if !strings.Contains(r.Text, want) {
				t.Errorf("version %s: no %s in\n%s", c.Version, want, r.Text)
			}
		}
		t.Logf("version %s in %s, notes %q\n%s", c.Version, time.Since(start), r.Notes, r.Text[:min(len(r.Text), 6000)])
	}
}
