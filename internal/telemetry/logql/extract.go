package logql

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// parseJSONPath reads a json extraction path: a.b, a["b c"], a[0], or ""
// for the label's own name.
func parseJSONPath(s, label string) ([]string, error) {
	if s == "" {
		return []string{label}, nil
	}
	var out []string
	i := 0
	for i < len(s) {
		switch s[i] {
		case '.':
			i++
		case '[':
			j := strings.IndexByte(s[i:], ']')
			if j < 0 {
				return nil, fmt.Errorf("unclosed [ in json path %q", s)
			}
			key := strings.TrimSpace(s[i+1 : i+j])
			if uq, err := strconv.Unquote(key); err == nil {
				key = uq
			} else if _, err := strconv.Atoi(key); err != nil {
				return nil, fmt.Errorf("invalid index %q in json path %q", key, s)
			}
			out = append(out, key)
			i += j + 1
		default:
			j := i
			for j < len(s) && s[j] != '.' && s[j] != '[' {
				j++
			}
			out = append(out, s[i:j])
			i = j
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty json path")
	}
	return out, nil
}

// jsonAt follows a path into decoded JSON and returns the value as text.
func jsonAt(v any, path []string) (string, bool) {
	for _, k := range path {
		switch x := v.(type) {
		case map[string]any:
			nv, ok := x[k]
			if !ok {
				return "", false
			}
			v = nv
		case []any:
			n, err := strconv.Atoi(k)
			if err != nil || n < 0 || n >= len(x) {
				return "", false
			}
			v = x[n]
		default:
			return "", false
		}
	}
	switch x := v.(type) {
	case string:
		return x, true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(x), true
	case nil:
		return "", true
	}
	b, _ := json.Marshal(v)
	return string(b), true
}

// ipRange is one address, a CIDR prefix or a from-to range.
type ipRange struct {
	from, to netip.Addr
}

func parseIPRange(s string) (ipRange, error) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		p = p.Masked()
		last := p.Addr()
		bits := last.BitLen() - p.Bits()
		b := last.AsSlice()
		for i := len(b) - 1; i >= 0 && bits > 0; i-- {
			n := min(bits, 8)
			b[i] |= byte(1<<n - 1)
			bits -= n
		}
		to, _ := netip.AddrFromSlice(b)
		return ipRange{p.Addr(), to}, nil
	}
	if a, b, ok := strings.Cut(s, "-"); ok {
		x, err1 := netip.ParseAddr(strings.TrimSpace(a))
		y, err2 := netip.ParseAddr(strings.TrimSpace(b))
		if err1 != nil || err2 != nil || x.Is4() != y.Is4() || y.Less(x) {
			return ipRange{}, fmt.Errorf("invalid IP range %q", s)
		}
		return ipRange{x, y}, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return ipRange{}, fmt.Errorf("invalid IP address, prefix or range %q", s)
	}
	return ipRange{a, a}, nil
}

func (r ipRange) contains(s string) bool {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return false
	}
	a = a.Unmap()
	return a.Is4() == r.from.Is4() && !a.Less(r.from) && !r.to.Less(a)
}

// inLine reports whether any address-looking word in the line is in range.
func (r ipRange) inLine(line string) bool {
	isAddr := func(c byte) bool {
		return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' || c == '.' || c == ':'
	}
	for i := 0; i < len(line); {
		if !isAddr(line[i]) {
			i++
			continue
		}
		j := i
		for j < len(line) && isAddr(line[j]) {
			j++
		}
		if w := strings.Trim(line[i:j], ".:"); len(w) >= 2 && r.contains(w) {
			return true
		}
		i = j
	}
	return false
}
