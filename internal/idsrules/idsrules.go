// Package idsrules is the typed model of WeManageIt's intrusion detection
// rules (Firewall Management FW7): which ET Open groups and signatures are
// turned off, suppressions, thresholds and custom alert rules. Core and the
// agent both validate a Ruleset and render its three files themselves, so
// nothing a person types reaches a Server as text: every value is checked
// against a fixed form and printed by this package.
//
// The files go only into WeManageIt's own directory on the host
// (HostDir), which the Suricata add-on mounts at ContainerDir. Every custom
// rule is an alert rule: Suricata runs as a passive IDS and drops nothing.
package idsrules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"wemanageit/internal/fwrules"
)

// Directories: HostDir is WeManageIt's own directory on the host, below the
// agent's host root; ContainerDir is where the Suricata add-on mounts it.
// RulesFile is the merged rule file suricata-update writes, on the host.
const (
	HostDir      = "etc/wmi-suricata"
	ContainerDir = "/etc/suricata/wmi"
	RulesFile    = "var/lib/wmi-suricata/rules/suricata.rules"
)

// The files a Ruleset renders.
const (
	FileDisable   = "disable.conf"
	FileThreshold = "threshold.config"
	FileCustom    = "custom.rules"
)

// Files are the rendered files by name.
var Files = []string{FileDisable, FileThreshold, FileCustom}

// Limits.
const (
	MaxDisabled   = 5000
	MaxSuppress   = 500
	MaxThresholds = 500
	MaxCustom     = 200
	// CustomSIDMin and CustomSIDMax are the local signature range custom
	// rules must use, so they never collide with ET Open's.
	CustomSIDMin = 1000000
	CustomSIDMax = 1999999
	maxSID       = 1<<31 - 1
	maxContent   = 64
)

// Digests of a state that is not a rendered Ruleset.
const (
	DigestAbsent  = "absent"
	DigestForeign = "foreign"
)

// Groups are the ET Open rule files a Ruleset may turn off whole: the
// noisiest, informational ones. Each is matched by suricata-update's
// "group:" form.
var Groups = []string{
	"emerging-adware_pup", "emerging-chat", "emerging-dns", "emerging-games", "emerging-hunting", "emerging-icmp_info",
	"emerging-inappropriate", "emerging-info", "emerging-p2p", "emerging-policy", "emerging-scan", "emerging-tor",
	"emerging-user_agents", "emerging-voip",
}

// Tracks for suppressions and thresholds.
var (
	suppressTracks  = []string{"by_src", "by_dst", "by_either"}
	thresholdTracks = []string{"by_src", "by_dst", "by_rule", "by_both"}
	thresholdTypes  = []string{"limit", "threshold", "both"}
	protos          = []string{"tcp", "udp", "icmp", "ip", "http", "tls", "dns", "ssh"}
	variables       = []string{"any", "$HOME_NET", "$EXTERNAL_NET"}
	messageRE       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 .,:_()/+-]{0,119}$`)
	portRE          = regexp.MustCompile(`^(any|[0-9]{1,5}(:[0-9]{1,5})?)$`)
)

// Suppress silences one signature for traffic from or to a network.
type Suppress struct {
	SID     int64  `json:"sid"`
	Track   string `json:"track"`
	Network string `json:"network"`
}

// Threshold limits how often one signature alerts.
type Threshold struct {
	SID     int64  `json:"sid"`
	Type    string `json:"type"`
	Track   string `json:"track"`
	Count   int    `json:"count"`
	Seconds int    `json:"seconds"`
}

// Custom is an alert rule written in WeManageIt: protocol, addresses and
// ports, and optionally bytes the packet must contain.
type Custom struct {
	SID        int64  `json:"sid"`
	Rev        int    `json:"rev"`
	Message    string `json:"message"`
	Proto      string `json:"proto"`
	Source     string `json:"source"`
	SourcePort string `json:"sourcePort"`
	Dest       string `json:"dest"`
	DestPort   string `json:"destPort"`
	// Content is text the packet must contain, at most 64 bytes of
	// printable ASCII; it is written to the rule as hex bytes.
	Content  string `json:"content,omitempty"`
	NoCase   bool   `json:"noCase,omitempty"`
	Priority int    `json:"priority"`
}

// Ruleset is WeManageIt's intrusion detection rules for a Server.
type Ruleset struct {
	DisabledGroups []string    `json:"disabledGroups"`
	Disabled       []int64     `json:"disabled"`
	Suppress       []Suppress  `json:"suppress"`
	Thresholds     []Threshold `json:"thresholds"`
	Custom         []Custom    `json:"custom"`
}

func validSID(n int64) bool { return n >= 1 && n <= maxSID }

// address checks a rule address: a variable, or an address or network.
func address(s string) (string, error) {
	s = strings.TrimSpace(s)
	if slices.Contains(variables, s) {
		return s, nil
	}
	p, err := fwrules.ParsePrefix(s)
	if err != nil {
		return "", fmt.Errorf("%q is not any, $HOME_NET, $EXTERNAL_NET, an address or a network", clip(s))
	}
	return fwrules.PrefixString(p), nil
}

func port(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		s = "any"
	}
	if !portRE.MatchString(s) {
		return "", fmt.Errorf("%q is not any, a port or a range like 1000:2000", clip(s))
	}
	if s == "any" {
		return s, nil
	}
	parts := strings.Split(s, ":")
	lo, _ := strconv.Atoi(parts[0])
	hi := lo
	if len(parts) == 2 {
		hi, _ = strconv.Atoi(parts[1])
	}
	if lo < 1 || hi > 65535 || lo > hi {
		return "", fmt.Errorf("ports are 1 to 65535, the lower first")
	}
	if lo == hi {
		return strconv.Itoa(lo), nil
	}
	return strconv.Itoa(lo) + ":" + strconv.Itoa(hi), nil
}

func clip(s string) string {
	if len(s) > 60 {
		s = s[:60]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// Normalize checks every value of a Ruleset and returns it in its one
// canonical form: lists sorted and without repeats, addresses masked.
func Normalize(rs Ruleset) (Ruleset, error) {
	out := Ruleset{DisabledGroups: []string{}, Disabled: []int64{}, Suppress: []Suppress{}, Thresholds: []Threshold{}, Custom: []Custom{}}
	for _, g := range rs.DisabledGroups {
		g = strings.TrimSpace(g)
		if !slices.Contains(Groups, g) {
			return out, fmt.Errorf("%q is not an ET Open group that can be turned off", clip(g))
		}
		if !slices.Contains(out.DisabledGroups, g) {
			out.DisabledGroups = append(out.DisabledGroups, g)
		}
	}
	sort.Strings(out.DisabledGroups)
	if len(rs.Disabled) > MaxDisabled {
		return out, fmt.Errorf("at most %d signatures can be turned off", MaxDisabled)
	}
	for _, sid := range rs.Disabled {
		if !validSID(sid) {
			return out, fmt.Errorf("signature ID %d is not 1 to %d", sid, maxSID)
		}
		if !slices.Contains(out.Disabled, sid) {
			out.Disabled = append(out.Disabled, sid)
		}
	}
	slices.Sort(out.Disabled)
	if len(rs.Suppress) > MaxSuppress {
		return out, fmt.Errorf("at most %d suppressions", MaxSuppress)
	}
	seen := map[string]bool{}
	for _, s := range rs.Suppress {
		if !validSID(s.SID) {
			return out, fmt.Errorf("signature ID %d is not 1 to %d", s.SID, maxSID)
		}
		if !slices.Contains(suppressTracks, s.Track) {
			return out, errors.New("a suppression tracks by_src, by_dst or by_either")
		}
		p, err := fwrules.ParsePrefix(s.Network)
		if err != nil {
			return out, fmt.Errorf("suppression of %d: %q is not an address or network", s.SID, clip(s.Network))
		}
		n := Suppress{SID: s.SID, Track: s.Track, Network: fwrules.PrefixString(p)}
		k := fmt.Sprint(n)
		if !seen[k] {
			seen[k] = true
			out.Suppress = append(out.Suppress, n)
		}
	}
	sort.Slice(out.Suppress, func(i, j int) bool { return fmt.Sprint(out.Suppress[i]) < fmt.Sprint(out.Suppress[j]) })
	if len(rs.Thresholds) > MaxThresholds {
		return out, fmt.Errorf("at most %d thresholds", MaxThresholds)
	}
	bySID := map[int64]bool{}
	for _, t := range rs.Thresholds {
		switch {
		case !validSID(t.SID):
			return out, fmt.Errorf("signature ID %d is not 1 to %d", t.SID, maxSID)
		case !slices.Contains(thresholdTypes, t.Type):
			return out, errors.New("a threshold is limit, threshold or both")
		case !slices.Contains(thresholdTracks, t.Track):
			return out, errors.New("a threshold tracks by_src, by_dst, by_rule or by_both")
		case t.Count < 1 || t.Count > 1000000:
			return out, errors.New("a threshold counts 1 to 1,000,000")
		case t.Seconds < 1 || t.Seconds > 86400:
			return out, errors.New("a threshold's period is 1 to 86,400 seconds")
		case bySID[t.SID]:
			return out, fmt.Errorf("signature %d has more than one threshold", t.SID)
		}
		bySID[t.SID] = true
		out.Thresholds = append(out.Thresholds, t)
	}
	sort.Slice(out.Thresholds, func(i, j int) bool { return out.Thresholds[i].SID < out.Thresholds[j].SID })
	if len(rs.Custom) > MaxCustom {
		return out, fmt.Errorf("at most %d custom rules", MaxCustom)
	}
	sids := map[int64]bool{}
	for _, c := range rs.Custom {
		n, err := normalizeCustom(c)
		if err != nil {
			return out, err
		}
		if sids[n.SID] {
			return out, fmt.Errorf("custom rules share signature ID %d", n.SID)
		}
		sids[n.SID] = true
		out.Custom = append(out.Custom, n)
	}
	sort.Slice(out.Custom, func(i, j int) bool { return out.Custom[i].SID < out.Custom[j].SID })
	return out, nil
}

func normalizeCustom(c Custom) (Custom, error) {
	n := Custom{SID: c.SID, Rev: c.Rev, Message: strings.TrimSpace(c.Message), Proto: strings.ToLower(strings.TrimSpace(c.Proto)), NoCase: c.NoCase, Priority: c.Priority, Content: c.Content}
	if n.Rev == 0 {
		n.Rev = 1
	}
	if n.Priority == 0 {
		n.Priority = 3
	}
	switch {
	case c.SID < CustomSIDMin || c.SID > CustomSIDMax:
		return n, fmt.Errorf("custom rules use signature IDs %d to %d", CustomSIDMin, CustomSIDMax)
	case n.Rev < 1 || n.Rev > 999:
		return n, errors.New("a revision is 1 to 999")
	case !messageRE.MatchString(n.Message):
		return n, fmt.Errorf("rule %d: the message is 1 to 120 letters, digits, spaces and . , : _ ( ) / + -", c.SID)
	case !slices.Contains(protos, n.Proto):
		return n, fmt.Errorf("rule %d: the protocol is one of %s", c.SID, strings.Join(protos, ", "))
	case n.Priority < 1 || n.Priority > 4:
		return n, errors.New("a priority is 1 (highest) to 4")
	case len(n.Content) > maxContent:
		return n, fmt.Errorf("rule %d: content is at most %d characters", c.SID, maxContent)
	}
	for i := 0; i < len(n.Content); i++ {
		if n.Content[i] < 0x20 || n.Content[i] > 0x7e {
			return n, fmt.Errorf("rule %d: content is printable ASCII", c.SID)
		}
	}
	if n.Content == "" {
		n.NoCase = false
	}
	var err error
	if n.Source, err = address(c.Source); err != nil {
		return n, err
	}
	if n.Dest, err = address(c.Dest); err != nil {
		return n, err
	}
	if n.SourcePort, err = port(c.SourcePort); err != nil {
		return n, err
	}
	if n.DestPort, err = port(c.DestPort); err != nil {
		return n, err
	}
	return n, nil
}

// Header is the first line of every rendered file.
const Header = "# Written by WeManageIt. Changes made here are replaced; change the intrusion detection rule set in WeManageIt."

// Render writes a normalised Ruleset's files.
func Render(rs Ruleset) map[string]string {
	var d, t, c strings.Builder
	for _, b := range []*strings.Builder{&d, &t, &c} {
		b.WriteString(Header + "\n")
	}
	for _, g := range rs.DisabledGroups {
		d.WriteString("group:" + g + ".rules\n")
	}
	for _, sid := range rs.Disabled {
		d.WriteString("1:" + strconv.FormatInt(sid, 10) + "\n")
	}
	for _, s := range rs.Suppress {
		fmt.Fprintf(&t, "suppress gen_id 1, sig_id %d, track %s, ip %s\n", s.SID, s.Track, s.Network)
	}
	for _, th := range rs.Thresholds {
		fmt.Fprintf(&t, "threshold gen_id 1, sig_id %d, type %s, track %s, count %d, seconds %d\n", th.SID, th.Type, th.Track, th.Count, th.Seconds)
	}
	for _, r := range rs.Custom {
		c.WriteString(RuleLine(r) + "\n")
	}
	return map[string]string{FileDisable: d.String(), FileThreshold: t.String(), FileCustom: c.String()}
}

// RuleLine is a custom rule in Suricata's language. Content is written as
// hex bytes, so no character of it can end the option or the rule.
func RuleLine(r Custom) string {
	var opts []string
	opts = append(opts, `msg:"WeManageIt `+r.Message+`"`)
	if r.Content != "" {
		hexes := make([]string, len(r.Content))
		for i := 0; i < len(r.Content); i++ {
			hexes[i] = fmt.Sprintf("%02X", r.Content[i])
		}
		opts = append(opts, `content:"|`+strings.Join(hexes, " ")+`|"`)
		if r.NoCase {
			opts = append(opts, "nocase")
		}
	}
	opts = append(opts, "sid:"+strconv.FormatInt(r.SID, 10), "rev:"+strconv.Itoa(r.Rev), "priority:"+strconv.Itoa(r.Priority), "metadata:wemanageit managed")
	return fmt.Sprintf("alert %s %s %s -> %s %s (%s;)", r.Proto, r.Source, r.SourcePort, r.Dest, r.DestPort, strings.Join(opts, "; "))
}

// FilesDigest identifies a set of files as they are on disk: absent when
// none of them exists.
func FilesDigest(files map[string]string) string {
	if len(files) == 0 {
		return DigestAbsent
	}
	h := sha256.New()
	for _, name := range Files {
		body, ok := files[name]
		fmt.Fprintf(h, "%s\x00%t\x00%d\x00", name, ok, len(body))
		h.Write([]byte(body))
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Digest is the digest of a Ruleset's rendered files.
func Digest(rs Ruleset) string { return FilesDigest(Render(rs)) }

// Listing is the files as one text, for a line diff; nil is no files.
func Listing(files map[string]string) string {
	if files == nil {
		return ""
	}
	var b strings.Builder
	for _, name := range Files {
		body, ok := files[name]
		if !ok {
			continue
		}
		b.WriteString("## " + name + "\n")
		b.WriteString(body)
		if body != "" && !strings.HasSuffix(body, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// Empty is the Ruleset that changes nothing in ET Open.
func Empty() Ruleset {
	rs, _ := Normalize(Ruleset{})
	return rs
}

// Broad reports what makes a change from prev to next hide more: a group
// turned off, a suppression of a network wider than an IPv4 /24 or an IPv6
// /48, or more than 50 signatures turned off at once. prev may be nil.
func Broad(prev *Ruleset, next Ruleset) []string {
	var why []string
	had := func(g string) bool { return prev != nil && slices.Contains(prev.DisabledGroups, g) }
	for _, g := range next.DisabledGroups {
		if !had(g) {
			why = append(why, "turns off the ET Open group "+g)
		}
	}
	old := map[string]bool{}
	if prev != nil {
		for _, s := range prev.Suppress {
			old[fmt.Sprint(s)] = true
		}
	}
	for _, s := range next.Suppress {
		if old[fmt.Sprint(s)] {
			continue
		}
		if p, err := netip.ParsePrefix(s.Network); err == nil && (p.Addr().Is4() && p.Bits() < 24 || !p.Addr().Is4() && p.Bits() < 48) {
			why = append(why, fmt.Sprintf("suppresses signature %d for the whole network %s", s.SID, s.Network))
		}
	}
	added := 0
	for _, sid := range next.Disabled {
		if prev == nil || !slices.Contains(prev.Disabled, sid) {
			added++
		}
	}
	if added > 50 {
		why = append(why, fmt.Sprintf("turns off %d signatures", added))
	}
	return why
}

// JSON is a Ruleset's canonical JSON.
func JSON(rs Ruleset) []byte {
	b, _ := json.Marshal(rs)
	return b
}

// Describe says what a Ruleset does, in a few words per part.
func Describe(rs Ruleset) []string {
	out := []string{}
	if len(rs.DisabledGroups) > 0 {
		out = append(out, "Groups off: "+strings.Join(rs.DisabledGroups, ", "))
	}
	if len(rs.Disabled) > 0 {
		out = append(out, fmt.Sprintf("%d signatures off", len(rs.Disabled)))
	}
	for _, s := range rs.Suppress {
		out = append(out, fmt.Sprintf("Suppress %d %s %s", s.SID, strings.ReplaceAll(s.Track, "_", " "), s.Network))
	}
	for _, t := range rs.Thresholds {
		out = append(out, fmt.Sprintf("%s %d: %d in %d s %s", strings.ToUpper(t.Type[:1])+t.Type[1:], t.SID, t.Count, t.Seconds, strings.ReplaceAll(t.Track, "_", " ")))
	}
	for _, c := range rs.Custom {
		out = append(out, fmt.Sprintf("Alert %d: %s", c.SID, c.Message))
	}
	return out
}
