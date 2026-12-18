package behave

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Offline reading bounds: lines longer than MaxLine are skipped (read past
// in bounded chunks, never held whole), files over MaxFile and directories
// with more than MaxFiles files are refused, at most MaxFileRecords
// records are kept from one file, MaxSourceRecords about one host and
// MaxRecords in all. Memory is bounded by MaxRecords records (each with
// strings cut to a few hundred bytes), one line of MaxLine bytes and, for
// CloudTrail, one document of MaxJSON bytes: a few gigabytes at worst,
// whatever the logs hold.
const (
	MaxLine          = 64 << 10
	MaxFile          = 2 << 30
	MaxJSON          = 256 << 20
	MaxFiles         = 1000
	MaxRecords       = 2_000_000
	MaxFileRecords   = 500_000
	MaxSourceRecords = 500_000
)

// Source describes what was read from one file.
type Source struct {
	Path    string `json:"path"`
	Format  string `json:"format"`
	Records int    `json:"records"`
	Skipped int    `json:"skipped"`
	Error   string `json:"error,omitempty"`
}

// reader accumulates records from files.
type reader struct {
	in      Input
	total   int
	full    bool
	capped  bool
	now     time.Time
	lastQry map[string]int
}

func (r *reader) room() bool {
	if r.total >= MaxRecords {
		r.full = true
		return false
	}
	r.total++
	return true
}

// ReadPath reads a log file, or every file in a directory and below it,
// in the formats the offline hunt knows: Zeek conn, dns, ssl and x509 logs
// (tab-separated or JSON), dnsmasq and Pi-hole logs, syslog and journal
// JSON (journalctl -o json), and CloudTrail JSON. Files in other formats
// are listed as unknown and skipped. now dates syslog lines without a year.
func ReadPath(path string, now time.Time) (Input, []Source, bool, error) {
	r := &reader{now: now, lastQry: map[string]int{}}
	var files []string
	info, err := os.Stat(path)
	if err != nil {
		return Input{}, nil, false, err
	}
	if info.IsDir() {
		err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			if d.Type().IsRegular() {
				if len(files) >= MaxFiles {
					return fmt.Errorf("more than %d files below %s: point at a smaller directory", MaxFiles, path)
				}
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			return Input{}, nil, false, err
		}
		sort.Strings(files)
	} else {
		files = []string{path}
	}
	var sources []Source
	for _, f := range files {
		src := r.readFile(f)
		// File names and errors come from the disk: cleaned before they
		// are printed anywhere.
		src.Path, src.Error = Clean(src.Path, 300), Clean(src.Error, 300)
		sources = append(sources, src)
	}
	if capSources(&r.in) || r.capped {
		r.full = true
	}
	r.in.Truncated = r.full
	return r.in, sources, r.full, nil
}

// capSources keeps at most MaxSourceRecords records about one host, in
// every kind together, and reports whether it dropped any.
func capSources(in *Input) bool {
	seen := map[string]int{}
	dropped := false
	keep := func(host string) bool {
		if seen[host] >= MaxSourceRecords {
			dropped = true
			return false
		}
		seen[host]++
		return true
	}
	in.Flows = slices.DeleteFunc(in.Flows, func(x Flow) bool { return !keep(x.Host) })
	in.DNS = slices.DeleteFunc(in.DNS, func(x DNS) bool { return !keep(x.Host) })
	in.Auth = slices.DeleteFunc(in.Auth, func(x Auth) bool { return !keep(x.Host) })
	in.Certs = slices.DeleteFunc(in.Certs, func(x Cert) bool { return !keep(x.Host) })
	in.Cloud = slices.DeleteFunc(in.Cloud, func(x Cloud) bool { return !keep(x.Account) })
	in.Syslog = slices.DeleteFunc(in.Syslog, func(x Syslog) bool { return !keep(x.Host) })
	return dropped
}

// DropAfter removes records later than limit (a clock skewed forward, or
// forged times) and says how many it removed.
func DropAfter(in *Input, limit time.Time) int {
	n := 0
	late := func(t time.Time) bool {
		if t.After(limit) {
			n++
			return true
		}
		return false
	}
	in.Flows = slices.DeleteFunc(in.Flows, func(x Flow) bool { return late(x.At) })
	in.DNS = slices.DeleteFunc(in.DNS, func(x DNS) bool { return late(x.At) })
	in.Auth = slices.DeleteFunc(in.Auth, func(x Auth) bool { return late(x.At) })
	in.Certs = slices.DeleteFunc(in.Certs, func(x Cert) bool { return late(x.At) })
	in.Cloud = slices.DeleteFunc(in.Cloud, func(x Cloud) bool { return late(x.At) })
	in.Syslog = slices.DeleteFunc(in.Syslog, func(x Syslog) bool { return late(x.At) })
	return n
}

// skipLine reads past the rest of an over-long line in bounded chunks.
func skipLine(br *bufio.Reader) error {
	for {
		_, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return err
	}
}

func (r *reader) readFile(path string) Source {
	src := Source{Path: path, Format: "unknown"}
	f, err := os.Open(path)
	if err != nil {
		src.Error = err.Error()
		return src
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > MaxFile {
		src.Error = "larger than 2 GiB"
		return src
	}
	br := bufio.NewReaderSize(f, 64<<10)
	head, _ := br.Peek(4096)
	if gz := bytes.HasPrefix(head, []byte{0x1f, 0x8b}); gz {
		src.Error = "compressed: decompress it first"
		return src
	}
	trimmed := bytes.TrimLeft(head, " \t\r\n\ufeff")
	switch {
	case bytes.HasPrefix(trimmed, []byte("{")) && bytes.Contains(head, []byte(`"Records"`)):
		src.Format = "cloudtrail"
		r.readCloudTrail(io.LimitReader(br, MaxJSON), &src)
		return src
	case bytes.HasPrefix(trimmed, []byte("#separator")):
		src.Format = "zeek"
	case bytes.HasPrefix(trimmed, []byte("{")):
		src.Format = "jsonl"
	default:
		src.Format = "text"
	}
	sc := bufio.NewScanner(br)
	sc.Buffer(make([]byte, 64<<10), MaxLine)
	var zeekPath string
	var fields []string
	for {
		if !sc.Scan() {
			if errors.Is(sc.Err(), bufio.ErrTooLong) {
				src.Skipped++
				// Skip the rest of the long line and go on.
				if err := skipLine(br); err != nil {
					break
				}
				sc = bufio.NewScanner(br)
				sc.Buffer(make([]byte, 64<<10), MaxLine)
				continue
			}
			break
		}
		line := sc.Text()
		if line == "" {
			continue
		}
		var ok bool
		switch src.Format {
		case "zeek":
			if strings.HasPrefix(line, "#") {
				k, v, _ := strings.Cut(line, "\t")
				switch k {
				case "#path":
					zeekPath = v
				case "#fields":
					fields = strings.Split(v, "\t")
				}
				continue
			}
			row := map[string]any{}
			vals := strings.Split(line, "\t")
			for i, f := range fields {
				if i < len(vals) && vals[i] != "-" && vals[i] != "(empty)" {
					row[f] = vals[i]
				}
			}
			ok = r.zeekRow(zeekPath, row)
		case "jsonl":
			var row map[string]any
			if json.Unmarshal([]byte(line), &row) != nil {
				src.Skipped++
				continue
			}
			ok = r.jsonRow(row, &src)
		default:
			ok = r.textLine(line, &src)
		}
		if ok {
			src.Records++
		} else {
			src.Skipped++
		}
		if r.full {
			break
		}
		if src.Records >= MaxFileRecords {
			src.Error = fmt.Sprintf("stopped after %d records from this file", MaxFileRecords)
			r.capped = true
			break
		}
	}
	if src.Records == 0 && src.Format == "text" {
		src.Format = "unknown"
	}
	return src
}

func str(row map[string]any, k string) string {
	switch v := row[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	case []any:
		var out []string
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return strings.Join(out, ",")
	}
	return ""
}

func num(row map[string]any, k string) float64 {
	f, _ := strconv.ParseFloat(str(row, k), 64)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

// epoch reads Zeek's ts (seconds, possibly fractional) or an RFC 3339 time.
func epoch(s string) time.Time {
	if f, err := strconv.ParseFloat(s, 64); err == nil && f > 0 && f < 1e11 {
		sec, frac := math.Modf(f)
		return time.Unix(int64(sec), int64(frac*1e9)).UTC()
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

// zeekRow reads a Zeek conn, dns, ssl or x509 row (by #path, or guessed
// from its fields in JSON).
func (r *reader) zeekRow(path string, row map[string]any) bool {
	at := epoch(str(row, "ts"))
	if at.IsZero() {
		return false
	}
	if path == "" {
		switch {
		case row["conn_state"] != nil || row["orig_bytes"] != nil:
			path = "conn"
		case row["query"] != nil:
			path = "dns"
		case row["certificate.subject"] != nil:
			path = "x509"
		case row["server_name"] != nil || row["validation_status"] != nil:
			path = "ssl"
		}
	}
	host := str(row, "_node_name")
	switch path {
	case "conn":
		if !r.room() {
			return false
		}
		r.in.Flows = append(r.in.Flows, Flow{At: at, Host: Clean(host, 100), Src: Clean(str(row, "id.orig_h"), 64), Dst: Clean(str(row, "id.resp_h"), 64),
			Port: int(num(row, "id.resp_p")), Proto: Clean(str(row, "proto"), 10), BytesOut: int64(num(row, "orig_bytes")), BytesIn: int64(num(row, "resp_bytes")), Conns: 1})
	case "dns":
		name := str(row, "query")
		if name == "" || !r.room() {
			return false
		}
		r.in.DNS = append(r.in.DNS, DNS{At: at, Host: Clean(host, 100), Client: Clean(str(row, "id.orig_h"), 64), Name: Clean(name, maxNameLen), RCode: Clean(str(row, "rcode_name"), 20)})
	case "ssl":
		if !r.room() {
			return false
		}
		c := Cert{At: at, Host: Clean(host, 100), Server: Clean(str(row, "id.resp_h"), 64), Name: Clean(str(row, "server_name"), maxNameLen),
			Subject: Clean(str(row, "subject"), 300), Issuer: Clean(str(row, "issuer"), 300)}
		if strings.Contains(str(row, "validation_status"), "self signed") && c.Subject == "" {
			c.Subject, c.Issuer = "(self-signed)", "(self-signed)"
		}
		if c.Subject == "" && c.Issuer == "" {
			r.total--
			return false
		}
		r.in.Certs = append(r.in.Certs, c)
	case "x509":
		if !r.room() {
			return false
		}
		r.in.Certs = append(r.in.Certs, Cert{At: at, Host: Clean(host, 100), Server: Clean(str(row, "host_cert"), 64), Name: Clean(str(row, "san.dns"), maxNameLen),
			Subject: Clean(str(row, "certificate.subject"), 300), Issuer: Clean(str(row, "certificate.issuer"), 300),
			NotBefore: epoch(str(row, "certificate.not_valid_before")), NotAfter: epoch(str(row, "certificate.not_valid_after"))})
	default:
		return false
	}
	return true
}

// jsonRow reads one JSON line: Zeek JSON, a journal entry or a CloudTrail
// record.
func (r *reader) jsonRow(row map[string]any, src *Source) bool {
	switch {
	case row["__REALTIME_TIMESTAMP"] != nil:
		src.Format = "journal"
		us, err := strconv.ParseInt(str(row, "__REALTIME_TIMESTAMP"), 10, 64)
		if err != nil {
			return false
		}
		msg := str(row, "MESSAGE")
		if b, ok := row["MESSAGE"].([]any); ok {
			var buf []byte
			for _, x := range b {
				if f, ok := x.(float64); ok && len(buf) < 4096 {
					buf = append(buf, byte(f))
				}
			}
			msg = string(buf)
		}
		prog := str(row, "SYSLOG_IDENTIFIER")
		if prog == "" {
			prog = str(row, "_COMM")
		}
		return r.syslog(time.UnixMicro(us).UTC(), str(row, "_HOSTNAME"), prog, msg)
	case row["eventName"] != nil && row["eventTime"] != nil:
		src.Format = "cloudtrail"
		return r.cloudRecord(row)
	case row["ts"] != nil:
		src.Format = "zeek-json"
		return r.zeekRow("", row)
	}
	return false
}

func (r *reader) readCloudTrail(rd io.Reader, src *Source) {
	dec := json.NewDecoder(rd)
	// Walk to the Records array and decode one record at a time.
	for {
		t, err := dec.Token()
		if err != nil {
			src.Error = "not CloudTrail JSON"
			return
		}
		if k, ok := t.(string); ok && k == "Records" {
			break
		}
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		src.Error = "not CloudTrail JSON"
		return
	}
	for dec.More() {
		var row map[string]any
		if err := dec.Decode(&row); err != nil {
			src.Error = "the file ends early or is not JSON"
			return
		}
		if r.cloudRecord(row) {
			src.Records++
		} else {
			src.Skipped++
		}
		if r.full {
			return
		}
	}
}

func (r *reader) cloudRecord(row map[string]any) bool {
	at, err := time.Parse(time.RFC3339, str(row, "eventTime"))
	if err != nil || !r.room() {
		return false
	}
	c := Cloud{At: at.UTC(), Account: Clean(str(row, "recipientAccountId"), 40), Action: Clean(str(row, "eventName"), 100),
		Source: Clean(str(row, "sourceIPAddress"), 100), Error: Clean(str(row, "errorCode"), 100)}
	if id, ok := row["userIdentity"].(map[string]any); ok {
		c.Root = str(id, "type") == "Root"
		c.Actor = str(id, "arn")
		if c.Actor == "" {
			c.Actor = str(id, "userName")
		}
		c.Actor = Clean(c.Actor, 200)
		if c.Account == "" {
			c.Account = Clean(str(id, "accountId"), 40)
		}
	}
	if extra, ok := row["additionalEventData"].(map[string]any); ok {
		switch str(extra, "MFAUsed") {
		case "Yes":
			c.MFA = "yes"
		case "No":
			c.MFA = "no"
		}
	}
	r.in.Cloud = append(r.in.Cloud, c)
	return true
}

var months = map[string]time.Month{"Jan": 1, "Feb": 2, "Mar": 3, "Apr": 4, "May": 5, "Jun": 6, "Jul": 7, "Aug": 8, "Sep": 9, "Oct": 10, "Nov": 11, "Dec": 12}

// textLine reads a syslog line (classic "Mmm dd hh:mm:ss host prog[pid]:
// msg" or with an RFC 3339 time), including dnsmasq and Pi-hole lines.
func (r *reader) textLine(line string, src *Source) bool {
	var at time.Time
	var rest string
	if len(line) > 16 && months[line[:3]] != 0 && line[3] == ' ' {
		day, _ := strconv.Atoi(strings.TrimSpace(line[4:6]))
		clock, err := time.Parse("15:04:05", line[7:15])
		if err != nil || day < 1 || day > 31 {
			return false
		}
		y := r.now.Year()
		at = time.Date(y, months[line[:3]], day, clock.Hour(), clock.Minute(), clock.Second(), 0, time.UTC)
		if at.After(r.now.Add(24 * time.Hour)) {
			at = at.AddDate(-1, 0, 0)
		}
		rest = line[16:]
	} else if sp := strings.IndexByte(line, ' '); sp > 0 {
		t, err := time.Parse(time.RFC3339Nano, line[:sp])
		if err != nil {
			return false
		}
		at, rest = t.UTC(), line[sp+1:]
	} else {
		return false
	}
	host, rest, _ := strings.Cut(rest, " ")
	tag, msg, ok := strings.Cut(rest, ": ")
	if !ok {
		return false
	}
	prog := tag
	if i := strings.IndexByte(tag, '['); i > 0 {
		prog = tag[:i]
	}
	if prog == "dnsmasq" || prog == "pihole-FTL" || prog == "pihole" {
		src.Format = "dnsmasq"
		return r.dnsmasq(at, host, msg)
	}
	if src.Format == "text" {
		src.Format = "syslog"
	}
	return r.syslog(at, host, prog, msg)
}

// dnsmasq reads a dnsmasq or Pi-hole line: queries name the client;
// replies and block lines mark the client's last query of that name.
func (r *reader) dnsmasq(at time.Time, host, msg string) bool {
	f := strings.Fields(msg)
	if len(f) < 3 {
		return false
	}
	switch {
	case strings.HasPrefix(f[0], "query[") && len(f) >= 4 && f[2] == "from":
		if !r.room() {
			return false
		}
		name := strings.ToLower(Clean(f[1], maxNameLen))
		r.in.DNS = append(r.in.DNS, DNS{At: at, Host: Clean(host, 100), Client: Clean(f[3], 64), Name: name})
		if len(r.lastQry) < 100000 {
			r.lastQry[name] = len(r.in.DNS) - 1
		}
		return true
	case (f[0] == "reply" || f[0] == "cached" || f[0] == "forwarded") && len(f) >= 4 && f[2] == "is":
		if i, ok := r.lastQry[strings.ToLower(f[1])]; ok && f[3] == "NXDOMAIN" {
			r.in.DNS[i].RCode = "NXDOMAIN"
		}
		return true
	case f[0] == "gravity" && f[1] == "blocked" && len(f) >= 3,
		f[0] == "regex" && len(f) >= 3 && (f[1] == "blacklisted" || f[1] == "denied"),
		(f[0] == "blacklisted" || f[0] == "exactly") && len(f) >= 2,
		strings.HasPrefix(f[0], "/etc/pihole/") && len(f) >= 2:
		name := f[len(f)-3]
		if len(f) < 3 || f[len(f)-2] != "is" {
			name = f[1]
		}
		if i, ok := r.lastQry[strings.ToLower(name)]; ok {
			r.in.DNS[i].Blocked = true
		}
		return true
	}
	return false
}

// syslog keeps a message, and reads sshd sign-ins from it.
func (r *reader) syslog(at time.Time, host, prog, msg string) bool {
	if !r.room() {
		return false
	}
	host, prog = Clean(host, 100), Clean(prog, 64)
	if len(msg) > 2048 {
		msg = msg[:2048]
	}
	r.in.Syslog = append(r.in.Syslog, Syslog{At: at, Host: host, Program: prog, Message: Clean(msg, 1024)})
	if prog == "sshd" || strings.HasPrefix(prog, "sshd-") {
		if a, ok := sshAuth(msg); ok {
			a.At, a.Host = at, host
			r.in.Auth = append(r.in.Auth, a)
		}
	}
	return true
}

// sshAuth reads "Failed password for [invalid user] NAME from ADDR port N"
// and "Accepted METHOD for NAME from ADDR port N".
func sshAuth(msg string) (Auth, bool) {
	f := strings.Fields(msg)
	if len(f) < 6 {
		return Auth{}, false
	}
	var a Auth
	i := 0
	switch {
	case f[0] == "Failed" && f[2] == "for":
		i = 3
	case f[0] == "Accepted" && f[2] == "for":
		a.OK, i = true, 3
	default:
		return Auth{}, false
	}
	if f[i] == "invalid" && i+2 < len(f) && f[i+1] == "user" {
		i += 2
	}
	if i+2 >= len(f) || f[i+1] != "from" {
		return Auth{}, false
	}
	a.User, a.Source = Clean(f[i], 64), Clean(f[i+2], 64)
	return a, true
}

// Split divides offline input at a cut-off: what came before builds the
// baseline, what came from cut until end is the window the detectors look
// at, and what came at or after end is left out.
func Split(in Input, cut, end time.Time) (Input, Baseline) {
	w := Input{Truncated: in.Truncated}
	b := Baseline{OutBytes: map[string][]int64{}, AuthSources: map[string]map[string]bool{}, Destinations: map[string]bool{}, Processes: map[string]bool{}}
	days := map[string]bool{}
	daily := map[string]map[string]int64{}
	after := func(t time.Time) bool { return !t.Before(end) }
	for _, f := range in.Flows {
		if after(f.At) {
			continue
		}
		if !f.At.Before(cut) {
			w.Flows = append(w.Flows, f)
			continue
		}
		d := f.At.UTC().Format("2006-01-02")
		days[d] = true
		h := f.Host
		if daily[h] == nil && len(daily) < DefaultLimits.MaxKeys {
			daily[h] = map[string]int64{}
		}
		if daily[h] != nil {
			daily[h][d] += f.BytesOut
		} else {
			b.Partial = true
		}
		if len(b.Destinations) < DefaultLimits.MaxKeys {
			b.Destinations[f.Host+"|"+f.Dst] = true
		} else if !b.Destinations[f.Host+"|"+f.Dst] {
			b.Partial = true
		}
		if f.Process != "" && len(b.Processes) < DefaultLimits.MaxKeys {
			b.Processes[f.Host+"|"+f.Process] = true
		} else if f.Process != "" && !b.Processes[f.Host+"|"+f.Process] {
			b.Partial = true
		}
	}
	for _, a := range in.Auth {
		if after(a.At) {
			continue
		}
		if !a.At.Before(cut) {
			w.Auth = append(w.Auth, a)
			continue
		}
		days[a.At.UTC().Format("2006-01-02")] = true
		if a.OK && a.User != "" {
			u := strings.ToLower(a.User)
			if b.AuthSources[u] == nil && len(b.AuthSources) < DefaultLimits.MaxKeys {
				b.AuthSources[u] = map[string]bool{}
			}
			if s := b.AuthSources[u]; s != nil && len(s) < DefaultLimits.MaxPerKey {
				s[a.Source] = true
			}
		}
	}
	for _, d := range in.DNS {
		if !d.At.Before(cut) && !after(d.At) {
			w.DNS = append(w.DNS, d)
		}
	}
	for _, c := range in.Certs {
		if !c.At.Before(cut) && !after(c.At) {
			w.Certs = append(w.Certs, c)
		}
	}
	for _, c := range in.Cloud {
		if !c.At.Before(cut) && !after(c.At) {
			w.Cloud = append(w.Cloud, c)
		}
	}
	for _, s := range in.Syslog {
		if !s.At.Before(cut) && !after(s.At) {
			w.Syslog = append(w.Syslog, s)
		}
	}
	b.Days = len(days)
	b.Partial = b.Partial || in.Truncated
	b.CountReach()
	for h, m := range daily {
		for _, d := range sortedKeys(m) {
			b.OutBytes[h] = append(b.OutBytes[h], m[d])
		}
		// A day with no outbound traffic for this host counts as zero.
		for len(b.OutBytes[h]) < b.Days {
			b.OutBytes[h] = append(b.OutBytes[h], 0)
		}
	}
	return w, b
}

// Span returns the earliest and latest time in the input.
func Span(in Input) (time.Time, time.Time) {
	var lo, hi time.Time
	see := func(t time.Time) {
		if t.IsZero() {
			return
		}
		if lo.IsZero() || t.Before(lo) {
			lo = t
		}
		if t.After(hi) {
			hi = t
		}
	}
	for _, x := range in.Flows {
		see(x.At)
	}
	for _, x := range in.DNS {
		see(x.At)
	}
	for _, x := range in.Auth {
		see(x.At)
	}
	for _, x := range in.Certs {
		see(x.At)
	}
	for _, x := range in.Cloud {
		see(x.At)
	}
	for _, x := range in.Syslog {
		see(x.At)
	}
	return lo, hi
}
