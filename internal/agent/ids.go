package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Intrusion detection reads (Firewall Management FW7). Suricata and Zeek run
// as Core add-ons and write their logs into WeManageIt's own directories on
// the host (agentprotocol.IDSSuricataLogDir and IDSZeekLogDir). The agent
// follows them from the cursors Core keeps: Suricata's hourly eve files in
// name order, and Zeek's current dns, ssl and http logs by inode and offset.
// It sends alerts, flow records (as traffic per minute), and DNS, TLS and
// HTTP records without URLs, bodies or cookies. Packets are sent only when
// Core asks, cut at MaxIDSPacketBytes. Nothing runs: files are read through
// -host-root and Docker's container list says which engines run. The only
// write is removing WeManageIt's own rotated log files once read and older
// than a day, so the add-ons do not fill the disk.

// eveName is a Suricata eve file the add-on writes: eve.json, or one per
// hour, eve-YYYYMMDD-HH.json.
var eveName = regexp.MustCompile(`^eve(-[0-9]{8}-[0-9]{2})?\.json$`)

// zeekLogs are the Zeek logs read, by cursor key.
var zeekLogs = map[string]string{"zeek.dns": "dns.log", "zeek.ssl": "ssl.log", "zeek.http": "http.log"}

// idsContainer is a container that may be an engine.
type idsContainer struct {
	ID, Name, Image, State, Command string
}

// idsSources is how an IDS read reaches the host; tests replace it.
type idsSources struct {
	root       string
	containers func(ctx context.Context) ([]idsContainer, error)
	local      map[netip.Addr]bool
	now        func() time.Time
}

// idsRead answers an IDSReadTask.
func (c *Client) idsRead(ctx context.Context, task agentprotocol.Task) agentprotocol.IDSRead {
	var in agentprotocol.IDSReadRequest
	if len(task.Body) > 0 && (len(task.Body) > 8192 || json.Unmarshal(task.Body, &in) != nil) {
		return emptyIDSRead(agentprotocol.IDSError, "Invalid request")
	}
	h := idsSources{root: c.config.HostRoot, now: time.Now, local: localAddrs()}
	if c.docker != nil {
		h.containers = func(ctx context.Context) ([]idsContainer, error) {
			var list []struct {
				ID      string `json:"Id"`
				Names   []string
				Image   string
				State   string
				Command string
			}
			if err := c.dockerJSON(ctx, "GET", "/containers/json?all=1", nil, &list); err != nil {
				return nil, err
			}
			out := make([]idsContainer, 0, len(list))
			for _, ct := range list {
				name := ""
				if len(ct.Names) > 0 {
					name = strings.TrimPrefix(ct.Names[0], "/")
				}
				out = append(out, idsContainer{ID: ct.ID, Name: name, Image: ct.Image, State: ct.State, Command: ct.Command})
			}
			return out, nil
		}
	}
	res := readIDS(ctx, h, in)
	if res.State == agentprotocol.IDSOK || res.State == agentprotocol.IDSNotFound {
		res.Managed = c.idsManager().state(ctx)
	}
	return res
}

func emptyIDSRead(state, msg string) agentprotocol.IDSRead {
	return agentprotocol.IDSRead{State: state, Message: msg, Engines: []agentprotocol.IDSEngine{}, Alerts: []agentprotocol.IDSAlert{}, Flows: []agentprotocol.TrafficFlow{},
		Records: []agentprotocol.IDSRecord{}, Cursors: map[string]string{}, CheckedAt: time.Now().UTC()}
}

// engineOf finds an engine's container: the first running one whose image
// is Suricata's or Zeek's, else a stopped one.
func engineOf(list []idsContainer, engine string) (idsContainer, bool) {
	var stopped *idsContainer
	for i, ct := range list {
		if !imageIs(ct.Image, engine) {
			continue
		}
		if ct.State == "running" {
			return ct, true
		}
		if stopped == nil {
			stopped = &list[i]
		}
	}
	if stopped != nil {
		return *stopped, true
	}
	return idsContainer{}, false
}

// suricataMode reads from a container's command line whether Suricata sits
// in the traffic's path: NFQUEUE (-q, --nfqueue) or an inline copy mode.
func suricataMode(command string) string {
	for _, f := range strings.Fields(command) {
		if f == "-q" || strings.HasPrefix(f, "--nfqueue") || strings.Contains(f, "copy-mode") || strings.HasPrefix(f, "--netmap") || f == "--simulate-ips" {
			return agentprotocol.IDSModeInline
		}
	}
	return agentprotocol.IDSModeIDS
}

// suricataInterface is the interface on a Suricata command line.
func suricataInterface(command string) string {
	f := strings.Fields(command)
	for i, a := range f {
		switch {
		case a == "-i" && i+1 < len(f):
			return printableAgent(f[i+1], 32)
		case strings.HasPrefix(a, "--af-packet="):
			return printableAgent(strings.TrimPrefix(a, "--af-packet="), 32)
		}
	}
	return ""
}

// readIDS reads both engines' logs from the cursors.
func readIDS(ctx context.Context, h idsSources, in agentprotocol.IDSReadRequest) agentprotocol.IDSRead {
	start := h.now()
	if h.root == "" {
		return emptyIDSRead(agentprotocol.IDSUnavailable, "Start the agent with -host-root to read intrusion detection logs")
	}
	res := emptyIDSRead(agentprotocol.IDSOK, "")
	var list []idsContainer
	if h.containers != nil {
		list, _ = h.containers(ctx)
	}
	maxAlerts := in.MaxAlerts
	if maxAlerts <= 0 || maxAlerts > agentprotocol.MaxIDSAlerts {
		maxAlerts = agentprotocol.MaxIDSAlerts
	}
	g := &idsAgg{in: in, local: h.local, flows: map[flowAggKey]*agentprotocol.TrafficFlow{}, now: h.now}
	budget := int64(agentprotocol.IDSReadBytes)
	found := false
	for _, engine := range []string{agentprotocol.IDSSuricata, agentprotocol.IDSZeek} {
		e := agentprotocol.IDSEngine{Engine: engine, State: agentprotocol.IDSAbsent}
		if ct, ok := engineOf(list, engine); ok {
			e.Container, e.Image = printableAgent(ct.Name, 120), printableAgent(ct.Image, 200)
			e.State = agentprotocol.IDSStopped
			if ct.State == "running" {
				e.State = agentprotocol.IDSRunning
			}
			if engine == agentprotocol.IDSSuricata {
				e.Mode, e.Interface = suricataMode(ct.Command), suricataInterface(ct.Command)
			}
		}
		dir := agentprotocol.IDSSuricataLogDir
		if engine == agentprotocol.IDSZeek {
			dir = agentprotocol.IDSZeekLogDir
		}
		abs := filepath.Join(h.root, filepath.FromSlash(dir))
		st, err := os.Lstat(abs)
		if err != nil || !st.IsDir() {
			if e.State != agentprotocol.IDSAbsent {
				found = true
				e.Message = "Its log directory /" + dir + " is missing; install it from the add-on so it writes there"
				res.Engines = append(res.Engines, e)
			}
			continue
		}
		found = true
		g.engine = engine
		if engine == agentprotocol.IDSSuricata {
			res.Cursors["suricata"], budget = readEve(abs, in.Cursors["suricata"], budget, g, h.now(), &res)
		} else {
			for key, name := range zeekLogs {
				res.Cursors[key], budget = readZeek(abs, name, in.Cursors[key], budget, g, &res)
			}
			res.Pruned += pruneRotated(filepath.Join(abs, "rotated"), regexp.MustCompile(`\.log(\.gz)?$`), "", h.now())
		}
		if engine == agentprotocol.IDSSuricata && g.stats != nil {
			e.RulesLoaded, e.RulesFailed = g.stats.loaded, g.stats.failed
		}
		if t := g.last[engine]; !t.IsZero() {
			tt := t.UTC()
			e.LastLog = &tt
		}
		res.Engines = append(res.Engines, e)
	}
	if !found {
		r := emptyIDSRead(agentprotocol.IDSNotFound, "No intrusion detection add-on on this Server")
		r.Engines = res.Engines
		return r
	}
	res.Alerts, res.Dropped = sampleAlerts(g.alerts, maxAlerts)
	res.Records, res.DroppedRecords = sampleRecords(g.records, agentprotocol.MaxIDSRecords)
	res.Flows = g.flowList(&res)
	res.Unparsed = g.unparsed
	res.TookMillis = h.now().Sub(start).Milliseconds()
	res.CheckedAt = h.now().UTC()
	return res
}

// readEve follows Suricata's eve files from the cursor
// "eve|<name>|<inode>|<offset>", in name order, within the budget. A first
// read starts at the end of the newest file. It then removes rotated files
// already read and older than a day.
func readEve(dir, cursor string, budget int64, g *idsAgg, now time.Time, res *agentprotocol.IDSRead) (string, int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return cursor, budget
	}
	var names []string
	for _, e := range entries {
		if eveName.MatchString(e.Name()) && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		if cursor == "" {
			// No file yet: read the first one from its start.
			cursor = "eve||0|0"
		}
		return cursor, budget
	}
	parts := strings.Split(cursor, "|")
	if len(parts) != 4 || parts[0] != "eve" {
		// First read: the newest file's end.
		name := names[len(names)-1]
		st, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			return cursor, budget
		}
		ino, _ := fileInode(st)
		return "eve|" + name + "|" + strconv.FormatUint(ino, 10) + "|" + strconv.FormatInt(st.Size(), 10), budget
	}
	curName, curInode := parts[1], parts[2]
	curOffset, _ := strconv.ParseInt(parts[3], 10, 64)
	out := cursor
	for _, name := range names {
		if name < curName {
			continue
		}
		path := filepath.Join(dir, name)
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		ino, _ := fileInode(st)
		inode := strconv.FormatUint(ino, 10)
		offset := int64(0)
		if name == curName && inode == curInode && curOffset <= st.Size() {
			offset = curOffset
		}
		if budget <= 0 {
			break
		}
		f, err := os.Open(path)
		if err != nil {
			break
		}
		_, _ = f.Seek(offset, io.SeekStart)
		buf, _ := io.ReadAll(io.LimitReader(f, budget))
		f.Close()
		if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
			buf = buf[:i+1]
		} else {
			buf = nil
		}
		budget -= int64(len(buf))
		for _, line := range bytes.Split(buf, []byte("\n")) {
			if len(bytes.TrimSpace(line)) > 0 {
				res.Lines++
				g.eve(line)
			}
		}
		out = "eve|" + name + "|" + inode + "|" + strconv.FormatInt(offset+int64(len(buf)), 10)
		curName = name
		if offset+int64(len(buf)) < st.Size() {
			// The budget ran out inside this file.
			break
		}
	}
	// Rotated files before the one being read are done with.
	res.Pruned += pruneRotated(dir, eveName, curName, now)
	return out, budget
}

// pruneRotated removes regular files directly in dir whose names match,
// sort before upTo (when set), and were last written more than IDSLogKeep
// ago. Links and directories are left alone.
func pruneRotated(dir string, match *regexp.Regexp, upTo string, now time.Time) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !match.MatchString(name) || (upTo != "" && name >= upTo) || name == "eve.json" {
			continue
		}
		st, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !st.Mode().IsRegular() || now.Sub(st.ModTime()) < agentprotocol.IDSLogKeep {
			continue
		}
		if os.Remove(filepath.Join(dir, name)) == nil {
			n++
		}
	}
	return n
}

// readZeek follows one Zeek log by "zeek|<name>|<inode>|<offset>". A first
// read starts at its end; a new inode (Zeek rotated it) starts at 0.
func readZeek(dir, name, cursor string, budget int64, g *idsAgg, res *agentprotocol.IDSRead) (string, int64) {
	path := filepath.Join(dir, name)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		if cursor == "" {
			// Not written yet: read it from its start once it is.
			cursor = "zeek|" + name + "|0|0"
		}
		return cursor, budget
	}
	ino, _ := fileInode(st)
	inode := strconv.FormatUint(ino, 10)
	offset := st.Size()
	parts := strings.Split(cursor, "|")
	if len(parts) == 4 && parts[0] == "zeek" && parts[1] == name {
		if parts[2] == inode {
			if n, err := strconv.ParseInt(parts[3], 10, 64); err == nil && n <= st.Size() {
				offset = n
			}
		} else {
			offset = 0
		}
	}
	if budget > 0 {
		if f, err := os.Open(path); err == nil {
			_, _ = f.Seek(offset, io.SeekStart)
			buf, _ := io.ReadAll(io.LimitReader(f, budget))
			f.Close()
			if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
				buf = buf[:i+1]
			} else {
				buf = nil
			}
			budget -= int64(len(buf))
			offset += int64(len(buf))
			kind := strings.TrimSuffix(name, ".log")
			for _, line := range bytes.Split(buf, []byte("\n")) {
				if len(bytes.TrimSpace(line)) > 0 && line[0] == '{' {
					res.Lines++
					g.zeek(kind, line)
				}
			}
		}
	}
	return "zeek|" + name + "|" + inode + "|" + strconv.FormatInt(offset, 10), budget
}

type flowAggKey struct {
	minute     time.Time
	dir, proto string
	remote     string
	port       int
}

type idsStats struct{ loaded, failed int }

// idsAgg gathers what one read found.
type idsAgg struct {
	in       agentprotocol.IDSReadRequest
	engine   string
	local    map[netip.Addr]bool
	now      func() time.Time
	alerts   []agentprotocol.IDSAlert
	records  []agentprotocol.IDSRecord
	flows    map[flowAggKey]*agentprotocol.TrafficFlow
	packets  int
	unparsed int
	stats    *idsStats
	last     map[string]time.Time
}

func (g *idsAgg) seen(t time.Time) {
	if g.last == nil {
		g.last = map[string]time.Time{}
	}
	if t.After(g.last[g.engine]) {
		g.last[g.engine] = t
	}
}

// eveTime reads Suricata's timestamps (2026-12-10T10:00:00.123456+0000).
func eveTime(s string) (time.Time, bool) {
	for _, layout := range []string{"2006-01-02T15:04:05.999999-0700", time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func cleanAddr(s string) string {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	return a.Unmap().WithZone("").String()
}

func validPort(p int) int {
	if p < 0 || p > 65535 {
		return 0
	}
	return p
}

// hexOnly keeps a fingerprint made of hex digits, letters, digits and
// underscores (JA4 has the form t13d1516h2_8daaf6152771_02713d6af862).
func hexOnly(s string, n int) string {
	if len(s) > n {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_') {
			return ""
		}
	}
	return s
}

type eveLine struct {
	Timestamp   string `json:"timestamp"`
	EventType   string `json:"event_type"`
	FlowID      int64  `json:"flow_id"`
	SrcIP       string `json:"src_ip"`
	SrcPort     int    `json:"src_port"`
	DestIP      string `json:"dest_ip"`
	DestPort    int    `json:"dest_port"`
	Proto       string `json:"proto"`
	AppProto    string `json:"app_proto"`
	CommunityID string `json:"community_id"`
	Alert       *struct {
		Action      string `json:"action"`
		GID         int64  `json:"gid"`
		SignatureID int64  `json:"signature_id"`
		Rev         int64  `json:"rev"`
		Signature   string `json:"signature"`
		Category    string `json:"category"`
		Severity    int    `json:"severity"`
	} `json:"alert"`
	Flow *struct {
		PktsToServer  int64  `json:"pkts_toserver"`
		PktsToClient  int64  `json:"pkts_toclient"`
		BytesToServer int64  `json:"bytes_toserver"`
		BytesToClient int64  `json:"bytes_toclient"`
		End           string `json:"end"`
	} `json:"flow"`
	DNS *struct {
		Type    string `json:"type"`
		RRName  string `json:"rrname"`
		RRType  string `json:"rrtype"`
		RCode   string `json:"rcode"`
		Queries []struct {
			RRName string `json:"rrname"`
			RRType string `json:"rrtype"`
		} `json:"queries"`
	} `json:"dns"`
	TLS *struct {
		SNI string `json:"sni"`
		JA3 *struct {
			Hash string `json:"hash"`
		} `json:"ja3"`
		JA3S *struct {
			Hash string `json:"hash"`
		} `json:"ja3s"`
		JA4 string `json:"ja4"`
	} `json:"tls"`
	HTTP *struct {
		Hostname  string `json:"hostname"`
		Method    string `json:"http_method"`
		Status    int    `json:"status"`
		UserAgent string `json:"http_user_agent"`
	} `json:"http"`
	Packet     string `json:"packet"`
	PacketInfo *struct {
		Linktype int `json:"linktype"`
	} `json:"packet_info"`
	Stats *struct {
		Detect *struct {
			Engines []struct {
				RulesLoaded int `json:"rules_loaded"`
				RulesFailed int `json:"rules_failed"`
			} `json:"engines"`
		} `json:"detect"`
	} `json:"stats"`
}

// eve takes one eve.json line.
func (g *idsAgg) eve(line []byte) {
	var e eveLine
	if len(line) > 1<<20 || json.Unmarshal(line, &e) != nil {
		g.unparsed++
		return
	}
	at, ok := eveTime(e.Timestamp)
	if !ok {
		g.unparsed++
		return
	}
	g.seen(at)
	src, dst := cleanAddr(e.SrcIP), cleanAddr(e.DestIP)
	proto := strings.ToLower(printableAgent(e.Proto, 16))
	switch e.EventType {
	case "stats":
		if e.Stats != nil && e.Stats.Detect != nil {
			s := idsStats{}
			for _, en := range e.Stats.Detect.Engines {
				s.loaded += max(en.RulesLoaded, 0)
				s.failed += max(en.RulesFailed, 0)
			}
			g.stats = &s
		}
	case "alert":
		if e.Alert == nil || src == "" || dst == "" {
			g.unparsed++
			return
		}
		a := agentprotocol.IDSAlert{At: at, Engine: agentprotocol.IDSSuricata, GID: e.Alert.GID, SID: e.Alert.SignatureID, Rev: e.Alert.Rev,
			Signature: printableAgent(e.Alert.Signature, 300), Category: printableAgent(e.Alert.Category, 120), Severity: e.Alert.Severity,
			Action: printableAgent(e.Alert.Action, 16), SrcIP: src, SrcPort: validPort(e.SrcPort), DstIP: dst, DstPort: validPort(e.DestPort), Proto: proto,
			AppProto: printableAgent(e.AppProto, 24), FlowID: e.FlowID, CommunityID: printableAgent(e.CommunityID, 64)}
		if a.Severity < 1 || a.Severity > 4 {
			a.Severity = 3
		}
		switch {
		case e.TLS != nil:
			a.Name = cleanHost(e.TLS.SNI)
			if e.TLS.JA3 != nil {
				a.JA3 = hexOnly(e.TLS.JA3.Hash, 32)
			}
			a.JA4 = hexOnly(e.TLS.JA4, 64)
		case e.HTTP != nil:
			a.Name = cleanHost(e.HTTP.Hostname)
		case e.DNS != nil:
			a.Name = cleanHost(eveQName(e))
		}
		if g.in.Packets && e.Packet != "" && g.packets < agentprotocol.MaxIDSPackets {
			if raw, err := base64.StdEncoding.DecodeString(e.Packet); err == nil && len(raw) > 0 {
				a.PacketLength = len(raw)
				if len(raw) > agentprotocol.MaxIDSPacketBytes {
					raw = raw[:agentprotocol.MaxIDSPacketBytes]
				}
				a.Packet, a.LinkType = raw, 1
				if e.PacketInfo != nil && e.PacketInfo.Linktype > 0 && e.PacketInfo.Linktype < 300 {
					a.LinkType = e.PacketInfo.Linktype
				}
				g.packets++
			}
		}
		g.alerts = append(g.alerts, a)
	case "flow":
		if !g.in.Flows || e.Flow == nil || src == "" || dst == "" {
			return
		}
		end := at
		if t, ok := eveTime(e.Flow.End); ok {
			end = t
		}
		g.flow(end, proto, src, dst, validPort(e.DestPort), e.Flow.BytesToServer, e.Flow.BytesToClient, e.Flow.PktsToServer, e.Flow.PktsToClient)
	case "dns":
		if !g.in.Records || e.DNS == nil || src == "" || dst == "" {
			return
		}
		rcode := strings.ToUpper(printableAgent(e.DNS.RCode, 16))
		if rcode == "" {
			// Queries carry no answer; answers say how it went.
			return
		}
		client, server := src, dst
		if e.SrcPort == 53 {
			client, server = dst, src
		}
		qtype := e.DNS.RRType
		if qtype == "" && len(e.DNS.Queries) > 0 {
			qtype = e.DNS.Queries[0].RRType
		}
		g.records = append(g.records, agentprotocol.IDSRecord{At: at, Engine: agentprotocol.IDSSuricata, Kind: agentprotocol.IDSRecordDNS, Client: client, Server: server, Port: 53,
			Name: cleanHost(eveQName(e)), RCode: rcode, QType: strings.ToUpper(printableAgent(qtype, 12))})
	case "tls":
		if !g.in.Records || e.TLS == nil || src == "" || dst == "" {
			return
		}
		r := agentprotocol.IDSRecord{At: at, Engine: agentprotocol.IDSSuricata, Kind: agentprotocol.IDSRecordTLS, Client: src, Server: dst, Port: validPort(e.DestPort),
			Name: cleanHost(e.TLS.SNI), JA4: hexOnly(e.TLS.JA4, 64)}
		if e.TLS.JA3 != nil {
			r.JA3 = hexOnly(e.TLS.JA3.Hash, 32)
		}
		if e.TLS.JA3S != nil {
			r.JA3S = hexOnly(e.TLS.JA3S.Hash, 32)
		}
		g.records = append(g.records, r)
	case "http":
		if !g.in.Records || e.HTTP == nil || src == "" || dst == "" {
			return
		}
		g.records = append(g.records, agentprotocol.IDSRecord{At: at, Engine: agentprotocol.IDSSuricata, Kind: agentprotocol.IDSRecordHTTP, Client: src, Server: dst,
			Port: validPort(e.DestPort), Name: cleanHost(e.HTTP.Hostname), Method: methodOnly(e.HTTP.Method), Status: validStatus(e.HTTP.Status),
			UserAgent: printableAgent(e.HTTP.UserAgent, 200)})
	}
}

func eveQName(e eveLine) string {
	if e.DNS == nil {
		return ""
	}
	if e.DNS.RRName != "" {
		return e.DNS.RRName
	}
	if len(e.DNS.Queries) > 0 {
		return e.DNS.Queries[0].RRName
	}
	return ""
}

// cleanHost keeps a host name of letters, digits, hyphens, underscores and
// dots, lowercased; anything else is left out.
func cleanHost(s string) string {
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
	if s == "" || len(s) > 253 {
		return ""
	}
	if i := strings.LastIndexByte(s, ':'); i > 0 && !strings.Contains(s[:i], ":") {
		s = s[:i] // host:port
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return s
}

func methodOnly(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) > 16 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return ""
		}
	}
	return s
}

func validStatus(n int) int {
	if n < 100 || n > 599 {
		return 0
	}
	return n
}

// flow adds a finished flow to the per-minute traffic, seen from the host:
// outgoing when the client is one of the host's addresses (or private while
// the server is public), incoming when the server is.
func (g *idsAgg) flow(end time.Time, proto, src, dst string, port int, toServer, toClient, pktServer, pktClient int64) {
	sa, _ := netip.ParseAddr(src)
	da, _ := netip.ParseAddr(dst)
	dir, remote := agentprotocol.FlowForward, dst
	switch {
	case g.local[sa] && g.local[da]:
		dir = agentprotocol.FlowLocal
	case g.local[sa]:
		dir = agentprotocol.FlowOut
	case g.local[da]:
		dir, remote = agentprotocol.FlowIn, src
	case sa.IsPrivate() && !da.IsPrivate():
		dir = agentprotocol.FlowOut
	case da.IsPrivate() && !sa.IsPrivate():
		dir, remote = agentprotocol.FlowIn, src
	}
	k := flowAggKey{minute: end.Truncate(time.Minute), dir: dir, proto: proto, remote: remote, port: port}
	f := g.flows[k]
	if f == nil {
		f = &agentprotocol.TrafficFlow{Minute: k.minute, Direction: dir, Proto: proto, Remote: remote, Port: port}
		g.flows[k] = f
	}
	toServer, toClient, pktServer, pktClient = max(toServer, 0), max(toClient, 0), max(pktServer, 0), max(pktClient, 0)
	if dir == agentprotocol.FlowIn {
		f.BytesIn, f.BytesOut, f.PacketsIn, f.PacketsOut = f.BytesIn+toServer, f.BytesOut+toClient, f.PacketsIn+pktServer, f.PacketsOut+pktClient
	} else {
		f.BytesOut, f.BytesIn, f.PacketsOut, f.PacketsIn = f.BytesOut+toServer, f.BytesIn+toClient, f.PacketsOut+pktServer, f.PacketsIn+pktClient
	}
	f.Connections++
}

// flowList returns the flows, the largest first when there are more than
// MaxTrafficRows.
func (g *idsAgg) flowList(res *agentprotocol.IDSRead) []agentprotocol.TrafficFlow {
	out := make([]agentprotocol.TrafficFlow, 0, len(g.flows))
	for _, f := range g.flows {
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool {
		bi, bj := out[i].BytesIn+out[i].BytesOut, out[j].BytesIn+out[j].BytesOut
		if bi != bj {
			return bi > bj
		}
		return out[i].Remote < out[j].Remote
	})
	if len(out) > agentprotocol.MaxTrafficRows {
		res.DroppedRecords += len(out) - agentprotocol.MaxTrafficRows
		out = out[:agentprotocol.MaxTrafficRows]
	}
	return out
}

type zeekLine struct {
	TS        float64 `json:"ts"`
	OrigH     string  `json:"id.orig_h"`
	RespH     string  `json:"id.resp_h"`
	RespP     int     `json:"id.resp_p"`
	Query     string  `json:"query"`
	QType     string  `json:"qtype_name"`
	RCode     string  `json:"rcode_name"`
	Server    string  `json:"server_name"`
	JA3       string  `json:"ja3"`
	JA3S      string  `json:"ja3s"`
	JA4       string  `json:"ja4"`
	Host      string  `json:"host"`
	Method    string  `json:"method"`
	Status    int     `json:"status_code"`
	UserAgent string  `json:"user_agent"`
}

// zeek takes one line of Zeek's dns, ssl or http log (JSON).
func (g *idsAgg) zeek(kind string, line []byte) {
	if !g.in.Records {
		return
	}
	var z zeekLine
	if len(line) > 1<<20 || json.Unmarshal(line, &z) != nil || z.TS <= 0 {
		g.unparsed++
		return
	}
	sec := int64(z.TS)
	at := time.Unix(sec, int64((z.TS-float64(sec))*1e9)).UTC()
	g.seen(at)
	client, server := cleanAddr(z.OrigH), cleanAddr(z.RespH)
	if client == "" || server == "" {
		g.unparsed++
		return
	}
	r := agentprotocol.IDSRecord{At: at, Engine: agentprotocol.IDSZeek, Client: client, Server: server, Port: validPort(z.RespP)}
	switch kind {
	case "dns":
		if z.RCode == "" {
			return
		}
		r.Kind, r.Name, r.RCode, r.QType = agentprotocol.IDSRecordDNS, cleanHost(z.Query), strings.ToUpper(printableAgent(z.RCode, 16)), strings.ToUpper(printableAgent(z.QType, 12))
	case "ssl":
		r.Kind, r.Name, r.JA3, r.JA3S, r.JA4 = agentprotocol.IDSRecordTLS, cleanHost(z.Server), hexOnly(z.JA3, 32), hexOnly(z.JA3S, 32), hexOnly(z.JA4, 64)
	case "http":
		r.Kind, r.Name, r.Method, r.Status, r.UserAgent = agentprotocol.IDSRecordHTTP, cleanHost(z.Host), methodOnly(z.Method), validStatus(z.Status), printableAgent(z.UserAgent, 200)
	default:
		return
	}
	g.records = append(g.records, r)
}

// sampleAlerts keeps at most n alerts, an even sample, the most severe
// first among equals in time.
func sampleAlerts(list []agentprotocol.IDSAlert, n int) ([]agentprotocol.IDSAlert, int) {
	if len(list) <= n {
		return list, 0
	}
	// Severity 1 alerts are always kept first.
	out := make([]agentprotocol.IDSAlert, 0, n)
	var rest []agentprotocol.IDSAlert
	for _, a := range list {
		if a.Severity == 1 && len(out) < n {
			out = append(out, a)
		} else {
			rest = append(rest, a)
		}
	}
	if room := n - len(out); room > 0 && len(rest) > 0 {
		step := float64(len(rest)) / float64(room)
		for i := 0; i < room; i++ {
			out = append(out, rest[int(float64(i)*step)])
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, len(list) - len(out)
}

func sampleRecords(list []agentprotocol.IDSRecord, n int) ([]agentprotocol.IDSRecord, int) {
	if len(list) <= n {
		return list, 0
	}
	out := make([]agentprotocol.IDSRecord, 0, n)
	step := float64(len(list)) / float64(n)
	for i := 0; i < n; i++ {
		out = append(out, list[int(float64(i)*step)])
	}
	return out, len(list) - n
}
