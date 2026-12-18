package probe

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// DNSResolveTypes lists the record types a DNS monitor can query.
var DNSResolveTypes = []string{"A", "AAAA", "CAA", "CNAME", "MX", "NS", "PTR", "SOA", "SRV", "TXT"}

const dnsTypeCAA = dnsmessage.Type(257)

// resolvConf is read for the default DNS server.
var resolvConf = "/etc/resolv.conf"

func init() {
	Register("dns", checkDNS)
	RegisterValidator("dns", func(s *Spec) error {
		if err := need("hostname", s.Hostname); err != nil {
			return err
		}
		if err := oneOf("record type", s.DNSResolveType, DNSResolveTypes...); err != nil {
			return err
		}
		return validPort(s.Port)
	})
}

// checkDNS queries the monitor's server for a record type and is up when
// the answer has records that satisfy the conditions.
func checkDNS(ctx context.Context, s *Spec, env *Env) Result {
	typeName := s.DNSResolveType
	if typeName == "" {
		typeName = "A"
	}
	qtype, known := dnsTypeByName(typeName)
	if !known {
		return fail("unknown record type %q", typeName)
	}
	name := strings.TrimSpace(s.Hostname)
	if qtype == dnsmessage.TypePTR {
		if ip := net.ParseIP(strings.Trim(name, "[]")); ip != nil {
			name = dnsReverseName(ip)
		}
	}
	if !strings.HasSuffix(name, ".") {
		name += "."
	}
	qname, err := dnsmessage.NewName(name)
	if err != nil {
		return fail("hostname %q is not a DNS name", s.Hostname)
	}
	server := strings.Trim(strings.TrimSpace(s.DNSResolveServer), "[]")
	if server == "" {
		server = dnsDefaultServer()
	}
	port := s.Port
	if port == 0 {
		port = 53
	}
	addr := net.JoinHostPort(server, strconv.Itoa(port))

	query, id, err := dnsQuery(qname, qtype)
	if err != nil {
		return fail("building query: %v", err)
	}
	start := time.Now()
	resp, err := dnsExchange(ctx, env, "udp", addr, query, id)
	if err == nil {
		var h dnsmessage.Header
		var p dnsmessage.Parser
		if h, err = p.Start(resp); err == nil && h.Truncated {
			resp, err = dnsExchange(ctx, env, "tcp", addr, query, id)
		}
	}
	latency := time.Since(start)
	if err != nil {
		return fail("DNS server %s: %s", addr, netErrText(err))
	}
	records, values, err := dnsAnswers(resp, qtype)
	var r Result
	switch {
	case err != nil:
		r = fail("%v", err)
	case len(records) == 0:
		r = fail("no %s records", typeName)
	default:
		held, cerr := matchConditions(s.Conditions, map[string][]string{"record": values})
		switch {
		case cerr != nil:
			r = fail("conditions: %v", cerr)
		case !held:
			r = fail("conditions not met: %s", strings.Join(records, ", "))
		default:
			r = ok("%s", strings.Join(records, ", "))
		}
	}
	r.Latency = latency
	return r
}

func dnsTypeByName(name string) (dnsmessage.Type, bool) {
	switch strings.ToUpper(name) {
	case "A":
		return dnsmessage.TypeA, true
	case "AAAA":
		return dnsmessage.TypeAAAA, true
	case "CAA":
		return dnsTypeCAA, true
	case "CNAME":
		return dnsmessage.TypeCNAME, true
	case "MX":
		return dnsmessage.TypeMX, true
	case "NS":
		return dnsmessage.TypeNS, true
	case "PTR":
		return dnsmessage.TypePTR, true
	case "SOA":
		return dnsmessage.TypeSOA, true
	case "SRV":
		return dnsmessage.TypeSRV, true
	case "TXT":
		return dnsmessage.TypeTXT, true
	}
	return 0, false
}

// dnsReverseName is the in-addr.arpa or ip6.arpa name of ip.
func dnsReverseName(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.%d.%d.in-addr.arpa.", v4[3], v4[2], v4[1], v4[0])
	}
	const hex = "0123456789abcdef"
	var b strings.Builder
	for i := len(ip) - 1; i >= 0; i-- {
		b.WriteByte(hex[ip[i]&0xf])
		b.WriteByte('.')
		b.WriteByte(hex[ip[i]>>4])
		b.WriteByte('.')
	}
	b.WriteString("ip6.arpa.")
	return b.String()
}

// dnsDefaultServer is the system's first nameserver, or 1.1.1.1.
func dnsDefaultServer() string {
	f, err := os.Open(resolvConf)
	if err != nil {
		return "1.1.1.1"
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			// Drop an IPv6 zone, which JoinHostPort would keep.
			host, _, _ := strings.Cut(fields[1], "%")
			if net.ParseIP(host) != nil {
				return host
			}
		}
	}
	return "1.1.1.1"
}

// dnsQuery builds a recursive query with an EDNS0 record allowing large
// UDP answers.
func dnsQuery(name dnsmessage.Name, qtype dnsmessage.Type) ([]byte, uint16, error) {
	var idb [2]byte
	rand.Read(idb[:])
	id := binary.BigEndian.Uint16(idb[:])
	b := dnsmessage.NewBuilder(make([]byte, 0, 512), dnsmessage.Header{ID: id, RecursionDesired: true})
	b.EnableCompression()
	if err := b.StartQuestions(); err != nil {
		return nil, 0, err
	}
	if err := b.Question(dnsmessage.Question{Name: name, Type: qtype, Class: dnsmessage.ClassINET}); err != nil {
		return nil, 0, err
	}
	if err := b.StartAdditionals(); err != nil {
		return nil, 0, err
	}
	var opt dnsmessage.ResourceHeader
	if err := opt.SetEDNS0(1232, dnsmessage.RCodeSuccess, false); err != nil {
		return nil, 0, err
	}
	if err := b.OPTResource(opt, dnsmessage.OPTResource{}); err != nil {
		return nil, 0, err
	}
	msg, err := b.Finish()
	return msg, id, err
}

// dnsExchange sends query over udp or tcp and returns the answer with the
// query's ID.
func dnsExchange(ctx context.Context, env *Env, network, addr string, query []byte, id uint16) ([]byte, error) {
	conn, err := env.dial(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	setConnDeadline(ctx, conn)
	if network == "tcp" {
		msg := make([]byte, 2+len(query))
		binary.BigEndian.PutUint16(msg, uint16(len(query)))
		copy(msg[2:], query)
		if _, err := conn.Write(msg); err != nil {
			return nil, err
		}
		for {
			var l [2]byte
			if _, err := io.ReadFull(conn, l[:]); err != nil {
				return nil, err
			}
			resp := make([]byte, binary.BigEndian.Uint16(l[:]))
			if _, err := io.ReadFull(conn, resp); err != nil {
				return nil, err
			}
			if len(resp) >= 2 && binary.BigEndian.Uint16(resp) == id {
				return resp, nil
			}
		}
	}
	if _, err := conn.Write(query); err != nil {
		return nil, err
	}
	buf := make([]byte, 65535)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return nil, err
		}
		if n >= 2 && binary.BigEndian.Uint16(buf) == id {
			return buf[:n], nil
		}
	}
}

// dnsAnswers lists the answer's records of qtype for the message and the
// values conditions see (Kuma's "record" variable).
func dnsAnswers(resp []byte, qtype dnsmessage.Type) (records, values []string, err error) {
	var p dnsmessage.Parser
	h, err := p.Start(resp)
	if err != nil {
		return nil, nil, fmt.Errorf("bad DNS answer: %v", err)
	}
	switch h.RCode {
	case dnsmessage.RCodeSuccess:
	case dnsmessage.RCodeNameError:
		return nil, nil, errors.New("NXDOMAIN: the name does not exist")
	default:
		return nil, nil, fmt.Errorf("DNS error %s", strings.TrimPrefix(h.RCode.String(), "RCode"))
	}
	if err := p.SkipAllQuestions(); err != nil {
		return nil, nil, fmt.Errorf("bad DNS answer: %v", err)
	}
	for {
		rh, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("bad DNS answer: %v", err)
		}
		if rh.Type != qtype {
			if err := p.SkipAnswer(); err != nil {
				return nil, nil, fmt.Errorf("bad DNS answer: %v", err)
			}
			continue
		}
		rec, val, err := dnsRecord(&p, rh.Type)
		if err != nil {
			return nil, nil, fmt.Errorf("bad %s record: %v", dnsTypeName(qtype), err)
		}
		records = append(records, rec)
		values = append(values, val)
	}
	return records, values, nil
}

func dnsTypeName(t dnsmessage.Type) string {
	if t == dnsTypeCAA {
		return "CAA"
	}
	return strings.TrimPrefix(t.String(), "Type")
}

func dnsName(n dnsmessage.Name) string {
	s := strings.TrimSuffix(n.String(), ".")
	if s == "" {
		return "."
	}
	return s
}

// dnsRecord formats one record and the value conditions compare.
func dnsRecord(p *dnsmessage.Parser, t dnsmessage.Type) (string, string, error) {
	switch t {
	case dnsmessage.TypeA:
		r, err := p.AResource()
		if err != nil {
			return "", "", err
		}
		s := net.IP(r.A[:]).String()
		return s, s, nil
	case dnsmessage.TypeAAAA:
		r, err := p.AAAAResource()
		if err != nil {
			return "", "", err
		}
		s := net.IP(r.AAAA[:]).String()
		return s, s, nil
	case dnsmessage.TypeCNAME:
		r, err := p.CNAMEResource()
		if err != nil {
			return "", "", err
		}
		s := dnsName(r.CNAME)
		return s, s, nil
	case dnsmessage.TypeNS:
		r, err := p.NSResource()
		if err != nil {
			return "", "", err
		}
		s := dnsName(r.NS)
		return s, s, nil
	case dnsmessage.TypePTR:
		r, err := p.PTRResource()
		if err != nil {
			return "", "", err
		}
		s := dnsName(r.PTR)
		return s, s, nil
	case dnsmessage.TypeMX:
		r, err := p.MXResource()
		if err != nil {
			return "", "", err
		}
		return fmt.Sprintf("%d %s", r.Pref, dnsName(r.MX)), dnsName(r.MX), nil
	case dnsmessage.TypeSRV:
		r, err := p.SRVResource()
		if err != nil {
			return "", "", err
		}
		return fmt.Sprintf("%d %d %d %s", r.Priority, r.Weight, r.Port, dnsName(r.Target)), dnsName(r.Target), nil
	case dnsmessage.TypeTXT:
		r, err := p.TXTResource()
		if err != nil {
			return "", "", err
		}
		s := strings.Join(r.TXT, "")
		return s, s, nil
	case dnsmessage.TypeSOA:
		r, err := p.SOAResource()
		if err != nil {
			return "", "", err
		}
		return fmt.Sprintf("%s %s serial %d refresh %d retry %d expire %d minimum %d",
			dnsName(r.NS), dnsName(r.MBox), r.Serial, r.Refresh, r.Retry, r.Expire, r.MinTTL), dnsName(r.NS), nil
	case dnsTypeCAA:
		r, err := p.UnknownResource()
		if err != nil {
			return "", "", err
		}
		d := r.Data
		if len(d) < 2 || len(d) < 2+int(d[1]) {
			return "", "", errors.New("too short")
		}
		tag, value := string(d[2:2+int(d[1])]), string(d[2+int(d[1]):])
		return fmt.Sprintf("%d %s %q", d[0], tag, value), value, nil
	}
	return "", "", fmt.Errorf("unsupported type %s", t)
}

// LookupDNS asks one DNS server (host or host:port, port 53 by default)
// for a name's records of a type and returns their values, as conditions
// see them. Nothing is cached, so the answer is the server's own now. It
// dials through the outbound guard like every check.
func LookupDNS(ctx context.Context, server, name, typeName string) ([]string, error) {
	qtype, known := dnsTypeByName(typeName)
	if !known {
		return nil, fmt.Errorf("unknown record type %q", typeName)
	}
	if !strings.HasSuffix(name, ".") {
		name += "."
	}
	qname, err := dnsmessage.NewName(name)
	if err != nil {
		return nil, fmt.Errorf("%q is not a DNS name", strings.TrimSuffix(name, "."))
	}
	addr := server
	if _, _, err := net.SplitHostPort(server); err != nil {
		addr = net.JoinHostPort(strings.Trim(server, "[]"), "53")
	}
	query, id, err := dnsQuery(qname, qtype)
	if err != nil {
		return nil, err
	}
	resp, err := dnsExchange(ctx, nil, "udp", addr, query, id)
	if err == nil {
		var h dnsmessage.Header
		var p dnsmessage.Parser
		if h, err = p.Start(resp); err == nil && h.Truncated {
			resp, err = dnsExchange(ctx, nil, "tcp", addr, query, id)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("DNS server %s: %s", addr, netErrText(err))
	}
	_, values, err := dnsAnswers(resp, qtype)
	return values, err
}
