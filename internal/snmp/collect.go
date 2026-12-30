package snmp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Groups are the usual tables a device is read by.
var Groups = []string{"system", "interfaces", "processor", "ups", "printer"}

// Device says what is read of a device, by Core or by an agent.
type Device struct {
	ID      string `json:"id,omitempty"`
	Address string `json:"address"` // host or host:port
	Config
	Groups []string `json:"groups"`
	OIDs   []OID    `json:"oids,omitempty"`
	// Interval is in seconds.
	Interval int `json:"interval"`
}

// OID is a number of the user's own choice: one value, or every value of a
// table's column.
type OID struct {
	OID    string `json:"oid"`
	Metric string `json:"metric"`
	Type   string `json:"type"` // gauge or counter
}

// Limits of a device.
const (
	MaxOIDs     = 100
	MinInterval = 10
	MaxInterval = 86400
	maxRows     = 2000 // of one table column
)

var metricRe = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]{0,199}$`)

// Check validates a device and fills in its port.
func (d *Device) Check() error {
	address, err := ParseAddress(d.Address)
	if err != nil {
		return fmt.Errorf("address: %w", err)
	}
	d.Address = address
	if err := d.Config.Check(); err != nil {
		return err
	}
	if len(d.Groups) == 0 && len(d.OIDs) == 0 {
		return errors.New("choose something to read")
	}
	for _, g := range d.Groups {
		if !slices.Contains(Groups, g) {
			return fmt.Errorf("groups: %s", strings.Join(Groups, ", "))
		}
	}
	slices.SortFunc(d.Groups, func(a, b string) int { return slices.Index(Groups, a) - slices.Index(Groups, b) })
	d.Groups = slices.Compact(d.Groups)
	if len(d.OIDs) > MaxOIDs {
		return fmt.Errorf("oids: at most %d", MaxOIDs)
	}
	names := map[string]bool{}
	for i := range d.OIDs {
		o := &d.OIDs[i]
		o.OID, o.Metric = CleanOID(o.OID), strings.TrimSpace(o.Metric)
		if !ValidOID(o.OID) {
			return fmt.Errorf("oids: %q is not a numeric OID like 1.3.6.1.2.1.1.3.0", o.OID)
		}
		if !metricRe.MatchString(o.Metric) {
			return fmt.Errorf("oids: %q is not a metric name; use letters, digits and _", o.Metric)
		}
		if names[o.Metric] {
			return fmt.Errorf("oids: %s is used twice", o.Metric)
		}
		names[o.Metric] = true
		if o.Type == "" {
			o.Type = "gauge"
		}
		if o.Type != "gauge" && o.Type != "counter" {
			return errors.New("oids: type is gauge or counter")
		}
	}
	if d.Interval < MinInterval || d.Interval > MaxInterval {
		return fmt.Errorf("interval: %d seconds to a day", MinInterval)
	}
	return nil
}

// ParseAddress returns a device's host:port; the port is 161 when left out.
func ParseAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	host, port := s, "161"
	if a, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil {
		host = a.String()
	} else if strings.Contains(s, ":") {
		if host, port, err = net.SplitHostPort(s); err != nil {
			return "", errors.New("a host or host:port")
		}
	}
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " /@?#\t\r\n") {
		return "", errors.New("a host or host:port")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", errors.New("the port is 1 to 65535")
	}
	return net.JoinHostPort(host, port), nil
}

// Timeout is how long one reading may take.
func (d *Device) Timeout() time.Duration {
	return min(time.Duration(d.Interval)*time.Second*9/10, time.Minute)
}

// Reading is what a device answered.
type Reading struct {
	// Text is the metrics in Prometheus' text format.
	Text string `json:"text"`
	// Notes say what the device does not have.
	Notes []string `json:"notes,omitempty"`
}

// Collect reads a device over conn. It fails when the device answers
// nothing; what it lacks is a note.
func Collect(ctx context.Context, conn net.Conn, d Device) (Reading, error) {
	r := &reader{c: New(conn, d.Config), ctx: ctx, types: map[string]string{}, lines: map[string][]string{}}
	// The uptime, which every agent has, tells a device that is there from
	// one that lacks a table.
	vars, err := r.c.Get(ctx, "1.3.6.1.2.1.1.3.0")
	var status ErrStatus
	if err != nil && !errors.As(err, &status) {
		return Reading{}, err
	}
	for _, g := range d.Groups {
		before := r.count
		var err error
		switch g {
		case "system":
			err = r.system(vars)
		case "interfaces":
			err = r.interfaces()
		case "processor":
			err = r.processor()
		case "ups":
			err = r.ups()
		case "printer":
			err = r.printer()
		}
		name := map[string]string{"system": "system", "interfaces": "interface", "processor": "processor or memory", "ups": "UPS", "printer": "printer supply"}[g]
		switch {
		case ctx.Err() != nil:
			return Reading{}, errTooSlow
		case err != nil:
			r.note("The %s values could not be read: %v", name, err)
		case r.count == before:
			r.note("The device has no %s values", name)
		}
	}
	for _, o := range d.OIDs {
		before := r.count
		text, err := r.own(o)
		switch {
		case ctx.Err() != nil:
			return Reading{}, errTooSlow
		case err != nil:
			r.note("%s could not be read: %v", o.Metric, err)
		case text:
			r.note("%s has text at %s, not a number", o.Metric, o.OID)
		case r.count == before:
			r.note("%s: the device has nothing at %s", o.Metric, o.OID)
		}
	}
	return Reading{Text: r.text(), Notes: r.notes}, nil
}

var errTooSlow = errors.New("the device answers, but too slowly to read it all in time")

// reader gathers a device's metrics.
type reader struct {
	c     *Client
	ctx   context.Context
	types map[string]string
	lines map[string][]string
	order []string
	notes []string
	count int
	long  bool // said that a table was cut
}

func (r *reader) note(format string, args ...any) {
	r.notes = append(r.notes, fmt.Sprintf(format, args...))
}

// add records a sample; labels are name and value pairs, and an empty value
// is left out.
func (r *reader) add(metric, kind string, v float64, labels ...string) {
	if r.types[metric] == "" {
		r.types[metric] = kind
		r.order = append(r.order, metric)
	}
	l := []string{}
	for i := 0; i+1 < len(labels); i += 2 {
		if labels[i+1] != "" {
			l = append(l, labels[i]+`="`+labelEscape.Replace(strings.ToValidUTF8(labels[i+1], "\uFFFD"))+`"`)
		}
	}
	set := ""
	if len(l) > 0 {
		set = "{" + strings.Join(l, ",") + "}"
	}
	r.lines[metric] = append(r.lines[metric], metric+set+" "+strconv.FormatFloat(v, 'f', -1, 64))
	r.count++
}

var labelEscape = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

func (r *reader) text() string {
	var b strings.Builder
	for _, m := range r.order {
		fmt.Fprintf(&b, "# TYPE %s %s\n", m, r.types[m])
		for _, l := range r.lines[m] {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// get reads single values, leaving out what the device does not have.
func (r *reader) get(oids ...string) (map[string]Var, error) {
	out := map[string]Var{}
	for chunk := range slices.Chunk(oids, 20) {
		vars, err := r.c.Get(r.ctx, chunk...)
		var status ErrStatus
		if errors.As(err, &status) && len(chunk) > 1 {
			// Version 1 refuses the whole request over one missing value,
			// and small devices one that is too long.
			for _, o := range chunk {
				one, err := r.c.Get(r.ctx, o)
				if err != nil && !errors.As(err, &status) {
					return nil, err
				}
				vars = append(vars, one...)
			}
		} else if err != nil && status == 0 {
			return nil, err
		}
		for _, v := range vars {
			if v.Err == nil {
				out[v.OID] = v
			}
		}
	}
	return out, nil
}

// column is a table's column by row index.
type column map[string]Var

func (r *reader) column(oid string) (column, []string, error) {
	vars, err := r.c.Walk(r.ctx, oid, maxRows)
	if err != nil {
		return nil, nil, err
	}
	if len(vars) == maxRows && !r.long {
		r.long = true
		r.note("The device has more than %d rows in a table; the rest are left out", maxRows)
	}
	out, index := column{}, []string{}
	for _, v := range vars {
		i := strings.TrimPrefix(v.OID, oid+".")
		out[i] = v
		index = append(index, i)
	}
	return out, index, nil
}

func (r *reader) columns(oids ...string) ([]column, []string, error) {
	out, index := make([]column, len(oids)), []string(nil)
	for i, o := range oids {
		c, rows, err := r.column(o)
		if err != nil {
			return nil, nil, err
		}
		out[i] = c
		if i == 0 {
			index = rows
		}
	}
	return out, index, nil
}

func (c column) text(i string) string {
	if v, ok := c[i]; ok {
		s, _ := v.Text()
		return strings.TrimSpace(s)
	}
	return ""
}

func (c column) number(i string) (float64, bool) {
	v, ok := c[i]
	if !ok {
		return 0, false
	}
	return v.Number()
}

// unsigned is a count in an Integer32 that grew past what one holds.
func unsigned(v float64) float64 {
	if v < 0 {
		v += 1 << 32
	}
	return v
}

// names gives every row a name that no other has: its own, with its index
// where two share one.
func names(index []string, of func(string) string) map[string]string {
	seen, out := map[string]int{}, map[string]string{}
	for _, i := range index {
		out[i] = cmp.Or(of(i), i)
		seen[out[i]]++
	}
	for i, n := range out {
		if seen[n] > 1 {
			out[i] = n + " (" + i + ")"
		}
	}
	return out
}

func (r *reader) system(uptime []Var) error {
	const base = "1.3.6.1.2.1.1."
	for _, v := range uptime {
		if n, ok := v.Number(); ok && v.Err == nil {
			r.add("snmp_uptime_seconds", "gauge", n/100)
		}
	}
	got, err := r.get(base+"1.0", base+"5.0", base+"6.0")
	if err != nil {
		return err
	}
	text := func(n string) string {
		c := column(got)
		return c.text(base + n)
	}
	if len(got) > 0 {
		r.add("snmp_device_info", "gauge", 1, "name", text("5.0"), "description", text("1.0"), "location", text("6.0"))
	}
	return nil
}

func (r *reader) interfaces() error {
	const ifs, ifx = "1.3.6.1.2.1.2.2.1.", "1.3.6.1.2.1.31.1.1.1."
	t, index, err := r.columns(ifs+"2", ifs+"5", ifs+"7", ifs+"8", ifs+"10", ifs+"16", ifs+"13", ifs+"19", ifs+"14", ifs+"20")
	if err != nil || len(index) == 0 {
		return err
	}
	descr, speed, admin, oper, in, out, inDrop, outDrop, inErr, outErr := t[0], t[1], t[2], t[3], t[4], t[5], t[6], t[7], t[8], t[9]
	x := make([]column, 5)
	if r.c.c.Version != "1" { // version 1 cannot carry 64-bit counters
		if x, _, err = r.columns(ifx+"1", ifx+"6", ifx+"10", ifx+"15", ifx+"18"); err != nil {
			return err
		}
	}
	name, hcIn, hcOut, high, alias := x[0], x[1], x[2], x[3], x[4]
	as := names(index, func(i string) string { return cmp.Or(name.text(i), descr.text(i)) })
	// Rows of one metric follow each other.
	each := func(f func(i, name string)) {
		for _, i := range index {
			f(i, as[i])
		}
	}
	state := func(metric string, c column) {
		each(func(i, n string) {
			if v, ok := c.number(i); ok {
				up := 0.0
				if v == 1 {
					up = 1
				}
				r.add(metric, "gauge", up, "interface", n)
			}
		})
	}
	counter := func(metric string, c, wide column, labels ...string) {
		each(func(i, n string) {
			v, ok := wide.number(i)
			if !ok {
				v, ok = c.number(i)
			}
			if ok {
				r.add(metric, "counter", v, append([]string{"interface", n}, labels...)...)
			}
		})
	}
	each(func(i, n string) {
		r.add("snmp_interface_info", "gauge", 1, "interface", n, "description", descr.text(i), "alias", alias.text(i))
	})
	state("snmp_interface_up", oper)
	state("snmp_interface_admin_up", admin)
	each(func(i, n string) {
		if v, ok := high.number(i); ok && v > 0 {
			r.add("snmp_interface_speed_bits_per_second", "gauge", v*1e6, "interface", n)
		} else if v, ok := speed.number(i); ok && v > 0 {
			r.add("snmp_interface_speed_bits_per_second", "gauge", v, "interface", n)
		}
	})
	counter("snmp_interface_receive_bytes_total", in, hcIn)
	counter("snmp_interface_transmit_bytes_total", out, hcOut)
	counter("snmp_interface_errors_total", inErr, nil, "direction", "in")
	counter("snmp_interface_errors_total", outErr, nil, "direction", "out")
	counter("snmp_interface_discards_total", inDrop, nil, "direction", "in")
	counter("snmp_interface_discards_total", outDrop, nil, "direction", "out")
	return nil
}

func (r *reader) processor() error {
	load, index, err := r.column("1.3.6.1.2.1.25.3.3.1.2")
	if err != nil {
		return err
	}
	if len(index) == 0 { // Cisco keeps its own table
		if load, index, err = r.column("1.3.6.1.4.1.9.9.109.1.1.1.1.7"); err != nil {
			return err
		}
	}
	for n, i := range index {
		if v, ok := load.number(i); ok {
			r.add("snmp_processor_load_percent", "gauge", v, "processor", strconv.Itoa(n+1))
		}
	}

	const storage = "1.3.6.1.2.1.25.2.3.1."
	t, index, err := r.columns(storage+"3", storage+"2", storage+"4", storage+"5", storage+"6")
	if err != nil {
		return err
	}
	descr, kind, units, size, used := t[0], t[1], t[2], t[3], t[4]
	as := names(index, descr.text)
	for _, what := range []struct {
		column
		memory, storage string
	}{{size, "snmp_memory_size_bytes", "snmp_storage_size_bytes"}, {used, "snmp_memory_used_bytes", "snmp_storage_used_bytes"}} {
		for _, i := range index {
			v, ok := what.number(i)
			u, known := units.number(i)
			if s, has := size.number(i); !ok || !known || !has || s == 0 {
				continue
			}
			switch strings.TrimPrefix(kind.text(i), "1.3.6.1.2.1.25.2.1.") {
			case "1", "2", "3": // other (buffers and cache), RAM and virtual memory
				r.add(what.memory, "gauge", unsigned(v)*u, "memory", as[i])
			default:
				r.add(what.storage, "gauge", unsigned(v)*u, "storage", as[i])
			}
		}
	}
	if len(index) > 0 {
		return nil
	}
	const pool = "1.3.6.1.4.1.9.9.48.1.1.1."
	if t, index, err = r.columns(pool+"2", pool+"5", pool+"6"); err != nil {
		return err
	}
	as = names(index, t[0].text)
	for _, total := range []bool{true, false} {
		for _, i := range index {
			u, ok := t[1].number(i)
			f, has := t[2].number(i)
			switch {
			case !ok || !has:
			case total:
				r.add("snmp_memory_size_bytes", "gauge", u+f, "memory", as[i])
			default:
				r.add("snmp_memory_used_bytes", "gauge", u, "memory", as[i])
			}
		}
	}
	return nil
}

// upsValue is a UPS's value: where it is, and what it counts in.
type upsValue struct {
	metric, oid string
	scale       float64
}

func (r *reader) ups() error {
	const std, apc = "1.3.6.1.2.1.33.1.", "1.3.6.1.4.1.318.1.1.1."
	got, err := r.get(std+"1.1.0", std+"1.2.0", std+"2.1.0", std+"2.3.0", std+"2.4.0", std+"2.5.0", std+"2.7.0", std+"4.1.0", std+"6.1.0")
	if err != nil {
		return err
	}
	onBattery := func(oid string, battery float64) {
		if v, ok := column(got).number(oid); ok {
			on := 0.0
			if v == battery {
				on = 1
			}
			r.add("snmp_ups_on_battery", "gauge", on)
		}
	}
	values := func(list ...upsValue) {
		for _, u := range list {
			if v, ok := column(got).number(u.oid); ok {
				r.add(u.metric, "gauge", v*u.scale)
			}
		}
	}
	if len(got) > 0 {
		r.add("snmp_ups_info", "gauge", 1, "manufacturer", column(got).text(std+"1.1.0"), "model", column(got).text(std+"1.2.0"))
		onBattery(std+"4.1.0", 5)
		values(upsValue{"snmp_ups_charge_percent", std + "2.4.0", 1}, upsValue{"snmp_ups_runtime_seconds", std + "2.3.0", 60},
			upsValue{"snmp_ups_battery_volts", std + "2.5.0", 0.1}, upsValue{"snmp_ups_temperature_celsius", std + "2.7.0", 1},
			upsValue{"snmp_ups_alarms", std + "6.1.0", 1})
		for _, c := range []struct{ metric, oid, label string }{{"snmp_ups_load_percent", std + "4.4.1.5", "output"}, {"snmp_ups_input_volts", std + "3.3.1.3", "input"}} {
			rows, index, err := r.column(c.oid)
			if err != nil {
				return err
			}
			for _, i := range index {
				if v, ok := rows.number(i); ok {
					r.add(c.metric, "gauge", v, c.label, i)
				}
			}
		}
		return nil
	}
	// APC's older cards have only its own tables.
	if got, err = r.get(apc+"1.1.1.0", apc+"2.2.1.0", apc+"2.2.2.0", apc+"2.2.3.0", apc+"3.2.1.0", apc+"4.1.1.0", apc+"4.2.3.0"); err != nil || len(got) == 0 {
		return err
	}
	r.add("snmp_ups_info", "gauge", 1, "manufacturer", "APC", "model", column(got).text(apc+"1.1.1.0"))
	onBattery(apc+"4.1.1.0", 3)
	values(upsValue{"snmp_ups_charge_percent", apc + "2.2.1.0", 1}, upsValue{"snmp_ups_runtime_seconds", apc + "2.2.3.0", 0.01},
		upsValue{"snmp_ups_temperature_celsius", apc + "2.2.2.0", 1})
	for _, u := range []struct{ metric, oid, label string }{{"snmp_ups_load_percent", apc + "4.2.3.0", "output"}, {"snmp_ups_input_volts", apc + "3.2.1.0", "input"}} {
		if v, ok := column(got).number(u.oid); ok {
			r.add(u.metric, "gauge", v, u.label, "1")
		}
	}
	return nil
}

func (r *reader) printer() error {
	const mib = "1.3.6.1.2.1.43."
	pages, index, err := r.column(mib + "10.2.1.4")
	if err != nil {
		return err
	}
	for _, i := range index {
		if v, ok := pages.number(i); ok && v >= 0 {
			marker := ""
			if len(index) > 1 {
				marker = i
			}
			r.add("snmp_printer_pages_total", "counter", v, "marker", marker)
		}
	}
	// A level or capacity below zero says "unknown", "no limit" or "some
	// left" instead of an amount.
	level := func(metric, label string, name func(string) string, index []string, most, left column) {
		as := names(index, name)
		for _, i := range index {
			m, ok := most.number(i)
			l, has := left.number(i)
			if ok && has && m > 0 && l >= 0 {
				r.add(metric, "gauge", float64(int(l/m*1000+0.5))/10, label, as[i])
			}
		}
	}
	t, index, err := r.columns(mib+"11.1.1.6", mib+"11.1.1.8", mib+"11.1.1.9")
	if err != nil {
		return err
	}
	level("snmp_printer_supply_percent", "supply", t[0].text, index, t[1], t[2])
	if t, index, err = r.columns(mib+"8.2.1.9", mib+"8.2.1.10", mib+"8.2.1.13", mib+"8.2.1.18"); err != nil {
		return err
	}
	level("snmp_printer_tray_percent", "tray", func(i string) string { return cmp.Or(t[2].text(i), t[3].text(i)) }, index, t[0], t[1])
	return nil
}

// own reads an OID of the user's: a value, or a column whose rows get the
// index label. text says that what is there is not a number.
func (r *reader) own(o OID) (text bool, err error) {
	got, err := r.get(o.OID)
	if err != nil {
		return false, err
	}
	if v, ok := got[o.OID]; ok {
		n, ok := v.Number()
		if ok {
			r.add(o.Metric, o.Type, n)
		}
		return !ok, nil
	}
	rows, index, err := r.column(o.OID)
	if err != nil {
		return false, err
	}
	for _, i := range index {
		if n, ok := rows.number(i); ok {
			r.add(o.Metric, o.Type, n, "index", i)
		} else {
			text = true
		}
	}
	return text, nil
}
