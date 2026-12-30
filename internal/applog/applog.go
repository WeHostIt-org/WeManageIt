// Package applog reads the log lines of firewall appliances that only send
// logs: the layouts of common products, CEF, key=value and JSON. It turns
// a line into named fields, and fields into who was refused or let through
// by which rule. It is pure: nothing here reads or sends anything.
package applog

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Layouts of a line.
const (
	KeyValue  = "keyvalue"  // name=value name="a value"
	CEF       = "cef"       // CEF:0|vendor|product|…|name=value
	JSON      = "json"      // an object; nested names are joined with dots
	PaloAlto  = "paloalto"  // PAN-OS TRAFFIC and THREAT, comma separated
	Filterlog = "filterlog" // pf's filterlog (OPNsense and pfSense)
	Netfilter = "netfilter" // the Linux kernel's IN= OUT= SRC= DST=
)

// Mapping says which fields hold what. Each list is tried in order; the
// first field with a value counts.
type Mapping struct {
	Source      []string `json:"source"`
	Destination []string `json:"destination"`
	Port        []string `json:"port"`
	Proto       []string `json:"proto"`
	Action      []string `json:"action"`
	Rule        []string `json:"rule"`
	// Blocked and Allowed are action values beyond the ones every product
	// uses (deny, drop, accept, …).
	Blocked []string `json:"blocked"`
	Allowed []string `json:"allowed"`
}

// Template is a product's layout and mapping.
type Template struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Layout string `json:"layout"`
	// Hint says what to turn on in the product.
	Hint    string  `json:"hint"`
	Mapping Mapping `json:"mapping"`
}

// Templates, in the order they are offered.
var Templates = []Template{
	{ID: "fortigate", Name: "Fortinet FortiGate", Layout: KeyValue, Hint: "Log & Report, Log Settings, Syslog: format default. Traffic, IPS and web filter logs are read.",
		Mapping: Mapping{Source: []string{"srcip"}, Destination: []string{"dstip"}, Port: []string{"dstport"}, Proto: []string{"proto"}, Action: []string{"action"}, Rule: []string{"attack", "policyname", "policyid"},
			Allowed: []string{"close", "timeout", "client-rst", "server-rst", "ip-conn", "start", "passthrough"}}},
	{ID: "sophos", Name: "Sophos Firewall", Layout: KeyValue, Hint: "System Services, Log Settings: a syslog server with the device standard format.",
		Mapping: Mapping{Source: []string{"src_ip"}, Destination: []string{"dst_ip"}, Port: []string{"dst_port"}, Proto: []string{"protocol"}, Action: []string{"log_subtype", "status"},
			Rule: []string{"signature_msg", "fw_rule_name", "fw_rule_id", "log_component"}}},
	{ID: "paloalto", Name: "Palo Alto Networks", Layout: PaloAlto, Hint: "Device, Server Profiles, Syslog: the default (comma separated) format, for Traffic and Threat logs.",
		Mapping: Mapping{Source: []string{"src"}, Destination: []string{"dst"}, Port: []string{"dport"}, Proto: []string{"proto"}, Action: []string{"action"}, Rule: []string{"threat", "rule"},
			Blocked: []string{"reset-client", "reset-server", "reset-both", "block-url", "block-ip", "random-drop", "sinkhole", "drop-icmp"}, Allowed: []string{"alert", "continue", "override", "wildfire-upload-success"}}},
	{ID: "pf", Name: "OPNsense and pfSense", Layout: Filterlog, Hint: "System, Settings, Logging, Remote: send the firewall (filter) log. Logging must be on for the rules.",
		Mapping: Mapping{Source: []string{"src"}, Destination: []string{"dst"}, Port: []string{"dport"}, Proto: []string{"proto"}, Action: []string{"action"}, Rule: []string{"tracker", "rule"}}},
	{ID: "netfilter", Name: "UniFi, OpenWrt and Other Linux Firewalls", Layout: Netfilter, Hint: "Turn on logging for the rules and send the system log.",
		Mapping: Mapping{Source: []string{"SRC"}, Destination: []string{"DST"}, Port: []string{"DPT"}, Proto: []string{"PROTO"}, Action: []string{"action"}, Rule: []string{"prefix"}}},
	{ID: "cef", Name: "Any Product That Sends CEF", Layout: CEF, Hint: "Common Event Format, as Check Point, Imperva, Trend Micro and many others can send.",
		Mapping: Mapping{Source: []string{"src"}, Destination: []string{"dst"}, Port: []string{"dpt"}, Proto: []string{"proto"}, Action: []string{"act", "outcome"}, Rule: []string{"cs1", "name"}}},
	{ID: "keyvalue", Name: "Any Product That Sends name=value", Layout: KeyValue, Hint: "Say which names hold the addresses, the port and the action.",
		Mapping: Mapping{Source: []string{"src", "src_ip", "srcip"}, Destination: []string{"dst", "dst_ip", "dstip"}, Port: []string{"dport", "dst_port", "dstport"}, Proto: []string{"proto", "protocol"}, Action: []string{"action"}, Rule: []string{"rule", "policy"}}},
	{ID: "json", Name: "Any Product That Sends JSON", Layout: JSON, Hint: "Say which fields hold the addresses, the port and the action. Write nested fields with dots, such as source.ip.",
		Mapping: Mapping{Source: []string{"src_ip", "source.ip"}, Destination: []string{"dest_ip", "dst_ip", "destination.ip"}, Port: []string{"dest_port", "dst_port", "destination.port"}, Proto: []string{"proto", "network.transport"},
			Action: []string{"action", "event.action"}, Rule: []string{"rule", "rule.name"}}},
}

// TemplateByID finds a template.
func TemplateByID(id string) (Template, bool) {
	i := slices.IndexFunc(Templates, func(t Template) bool { return t.ID == id })
	if i < 0 {
		return Template{}, false
	}
	return Templates[i], true
}

// Limits of one line and a mapping.
const (
	maxLine   = 64 << 10
	maxFields = 400
	maxNames  = 10
	maxName   = 80
)

// Check refuses a mapping that could not read anything, or is too large.
func (m Mapping) Check() error {
	if len(m.Source) == 0 || len(m.Action) == 0 {
		return errors.New("Say which fields hold the source address and the action")
	}
	for _, list := range [][]string{m.Source, m.Destination, m.Port, m.Proto, m.Action, m.Rule, m.Blocked, m.Allowed} {
		if len(list) > 2*maxNames {
			return errors.New("At most 20 names each")
		}
		for _, s := range list {
			if s == "" || len(s) > maxName || strings.ContainsAny(s, "\r\n\t\x00") {
				return errors.New("A name is one line of up to 80 characters")
			}
		}
	}
	return nil
}

// Record is what a line says.
type Record struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Port        int    `json:"port"`
	Proto       string `json:"proto"`
	// Action is block or allow; Raw is the product's own word.
	Action string `json:"action"`
	Raw    string `json:"raw"`
	Rule   string `json:"rule"`
}

// Read turns a line into a record. ok is false for lines that are not
// about traffic: no source address, or an action nobody told it about.
func Read(layout string, m Mapping, line string) (Record, bool) {
	f := Fields(layout, line)
	if len(f) == 0 {
		return Record{}, false
	}
	first := func(names []string) string {
		for _, n := range names {
			if v := strings.TrimSpace(f[n]); v != "" && v != "N/A" {
				return v
			}
		}
		return ""
	}
	r := Record{Raw: first(m.Action), Rule: first(m.Rule), Proto: protoName(first(m.Proto))}
	src, ok := address(first(m.Source))
	if !ok {
		return Record{}, false
	}
	r.Source = src
	r.Destination, _ = address(first(m.Destination))
	if p, err := strconv.Atoi(first(m.Port)); err == nil && p > 0 && p < 65536 {
		r.Port = p
	}
	if r.Action = actionOf(r.Raw, m); r.Action == "" {
		return r, false
	}
	return r, true
}

func address(s string) (string, bool) {
	s = strings.Trim(s, "[]")
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone("").String(), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().WithZone("").String(), true
	}
	return "", false
}

func protoName(s string) string {
	switch s = strings.ToLower(s); s {
	case "1":
		return "icmp"
	case "6":
		return "tcp"
	case "17":
		return "udp"
	case "47":
		return "gre"
	case "50":
		return "esp"
	case "58":
		return "icmpv6"
	}
	return s
}

var (
	blockedWords = []string{"deny", "denied", "drop", "dropped", "block", "blocked", "reject", "rejected", "discard", "discarded", "prevent", "prevented", "reset", "failure"}
	allowedWords = []string{"accept", "accepted", "allow", "allowed", "pass", "passed", "permit", "permitted", "success"}
)

func actionOf(raw string, m Mapping) string {
	in := func(list []string) bool {
		return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, raw) })
	}
	switch {
	case raw == "":
		return ""
	case in(m.Blocked):
		return "block"
	case in(m.Allowed):
		return "allow"
	case in(blockedWords):
		return "block"
	case in(allowedWords):
		return "allow"
	}
	return ""
}

// Fields reads a line's fields; nil when it is not of the layout.
func Fields(layout, line string) map[string]string {
	if len(line) > maxLine {
		line = line[:maxLine]
	}
	switch layout {
	case KeyValue:
		return keyValues(line)
	case CEF:
		return cef(line)
	case JSON:
		return jsonFields(line)
	case PaloAlto:
		return paloAlto(line)
	case Filterlog:
		return filterlog(line)
	case Netfilter:
		return netfilter(line)
	}
	return nil
}

// keyValues reads name=value and name="a value" anywhere in a line. A
// quote inside a value is written \".
func keyValues(line string) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(line) && len(out) < maxFields; {
		eq := strings.IndexByte(line[i:], '=')
		if eq < 0 {
			break
		}
		eq += i
		start := eq
		for start > i && isNameByte(line[start-1]) {
			start--
		}
		name := line[start:eq]
		i = eq + 1
		var value string
		if i < len(line) && line[i] == '"' {
			var b strings.Builder
			for i++; i < len(line) && line[i] != '"'; i++ {
				if line[i] == '\\' && i+1 < len(line) && (line[i+1] == '"' || line[i+1] == '\\') {
					i++
				}
				b.WriteByte(line[i])
			}
			i++
			value = b.String()
		} else {
			end := i
			for end < len(line) && line[end] != ' ' && line[end] != '\t' {
				end++
			}
			value, i = strings.TrimRight(line[i:end], ",;"), end
		}
		if _, twice := out[name]; name != "" && !twice {
			out[name] = value
		}
	}
	return out
}

func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.'
}

// cef reads the Common Event Format: seven header fields divided by |, and
// name=value where a value runs, spaces included, to the next name.
func cef(line string) map[string]string {
	i := strings.Index(line, "CEF:")
	if i < 0 {
		return nil
	}
	var head []string
	var b strings.Builder
	rest := ""
	for s, j := line[i+4:], 0; j < len(s); j++ {
		if s[j] == '\\' && j+1 < len(s) && (s[j+1] == '|' || s[j+1] == '\\') {
			j++
			b.WriteByte(s[j])
			continue
		}
		if s[j] == '|' {
			head = append(head, b.String())
			b.Reset()
			if len(head) == 7 {
				rest = s[j+1:]
				break
			}
			continue
		}
		b.WriteByte(s[j])
	}
	if len(head) < 7 {
		return nil
	}
	out := map[string]string{"vendor": head[1], "product": head[2], "signature": head[4], "name": head[5], "severity": head[6]}
	at := cefName.FindAllStringSubmatchIndex(rest, maxFields)
	for n, m := range at {
		end := len(rest)
		if n+1 < len(at) {
			end = at[n+1][0]
		}
		out[rest[m[2]:m[3]]] = strings.NewReplacer(`\=`, "=", `\\`, `\`, `\n`, " ", `\r`, " ").Replace(strings.TrimSpace(rest[m[1]:end]))
	}
	return out
}

var cefName = regexp.MustCompile(`(?:^|\s)([A-Za-z0-9_.\-]+)=`)

func jsonFields(line string) map[string]string {
	i := strings.IndexByte(line, '{')
	if i < 0 {
		return nil
	}
	d := json.NewDecoder(strings.NewReader(line[i:]))
	d.UseNumber()
	var v map[string]any
	if d.Decode(&v) != nil {
		return nil
	}
	out := map[string]string{}
	flatten(out, "", v, 0)
	return out
}

func flatten(out map[string]string, prefix string, v any, depth int) {
	if len(out) >= maxFields || depth > 8 {
		return
	}
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			name := k
			if prefix != "" {
				name = prefix + "." + k
			}
			flatten(out, name, e, depth+1)
		}
	case []any:
		if len(x) > 0 {
			flatten(out, prefix, x[0], depth+1)
		}
	case string:
		out[prefix] = x
	case json.Number:
		out[prefix] = x.String()
	case bool:
		out[prefix] = strconv.FormatBool(x)
	}
}

// row reads one line of comma-separated values.
func row(s string) []string {
	r := csv.NewReader(strings.NewReader(s))
	r.LazyQuotes, r.FieldsPerRecord = true, -1
	f, _ := r.Read()
	return f
}

var panosStart = regexp.MustCompile(`\d+,\d{4}/\d\d/\d\d \d\d:\d\d:\d\d,[^,]*,(?:TRAFFIC|THREAT),`)

// paloAlto reads PAN-OS's default TRAFFIC and THREAT layout, whose first
// 31 columns are the same.
func paloAlto(line string) map[string]string {
	at := panosStart.FindStringIndex(line)
	if at == nil {
		return nil
	}
	f := row(line[at[0]:])
	if len(f) < 31 {
		return nil
	}
	out := map[string]string{"type": f[3], "subtype": f[4], "src": f[7], "dst": f[8], "rule": f[11], "app": f[14], "from": f[16], "to": f[17],
		"sport": f[24], "dport": f[25], "proto": f[29], "action": f[30]}
	if f[3] == "THREAT" && len(f) > 34 {
		out["threat"], out["severity"] = f[32], f[34]
	}
	return out
}

var filterlogStart = regexp.MustCompile(`(?:^|[\s>])filterlog(?:\[\d+\])?:?\s+`)

// filterlog reads pf's comma-separated log, IPv4 and IPv6. A log pipeline
// that already took the program's name away leaves only the values.
func filterlog(line string) map[string]string {
	if at := filterlogStart.FindStringIndex(line); at != nil {
		line = line[at[1]:]
	}
	if i := strings.LastIndex(line, "] "); i >= 0 {
		line = line[i+2:] // RFC 5424 structured data
	}
	f := row(strings.TrimSpace(line))
	if len(f) < 17 {
		return nil
	}
	out := map[string]string{"rule": f[0], "tracker": f[3], "interface": f[4], "reason": f[5], "action": f[6], "direction": f[7]}
	proto, src := 16, 18
	if f[8] == "6" {
		proto, src = 12, 15
	} else if f[8] != "4" {
		return nil
	}
	if len(f) <= src+1 {
		return nil
	}
	out["proto"], out["src"], out["dst"] = f[proto], f[src], f[src+1]
	if p := strings.ToLower(f[proto]); (p == "tcp" || p == "udp") && len(f) > src+3 {
		out["sport"], out["dport"] = f[src+2], f[src+3]
	}
	return out
}

var logPrefix = regexp.MustCompile(`([^\s\[\]][^\[\]]*?)\]?:?\s*IN=`)

// netfilter reads the kernel's LOG target. The action is not in the line:
// it is told from the rule's log prefix, as UFW ("[UFW BLOCK] "), UniFi
// ("[WAN_LOCAL-default-D]") and OpenWrt ("reject wan in: ") write it.
func netfilter(line string) map[string]string {
	i := strings.Index(line, "IN=")
	if i < 0 || !strings.Contains(line[i:], "SRC=") {
		return nil
	}
	out := keyValues(line[i:])
	if m := logPrefix.FindStringSubmatch(line[:i+3]); m != nil {
		prefix := strings.TrimSpace(m[1])
		if at := strings.LastIndex(prefix, ": "); at >= 0 {
			prefix = strings.TrimSpace(prefix[at+2:]) // the syslog header
		}
		out["prefix"] = prefix
		upper := strings.ToUpper(prefix)
		has := func(words ...string) bool {
			return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(upper, w) })
		}
		switch {
		case has("BLOCK", "DROP", "REJECT", "DENY", "DENIED"), strings.HasSuffix(upper, "-D"), strings.HasSuffix(upper, "-R"):
			out["action"] = "block"
		case has("ALLOW", "ACCEPT", "PASS"), strings.HasSuffix(upper, "-A"), strings.HasSuffix(upper, "-RET"):
			out["action"] = "allow"
		}
	}
	return out
}
