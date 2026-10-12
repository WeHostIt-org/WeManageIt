package websites

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// Operation is one change to a content file, addressed by JSON pointer.
// set replaces a value (or adds a key to an object); insert adds an array
// element at the pointer's index (or "-" to append); remove deletes an
// array element or object key. Base is the value the editor saw, checked
// before set and remove so upstream edits are never overwritten.
type Operation struct {
	Op      string          `json:"op"`
	Path    string          `json:"path"`
	Pointer string          `json:"pointer"`
	Value   json.RawMessage `json:"value,omitempty"`
	Base    json.RawMessage `json:"base,omitempty"`
}

// ErrConflict reports that a value changed since the editor read it.
var ErrConflict = errors.New("The content changed since it was edited")

// node is a parsed JSON value with its byte span in the source.
type node struct {
	start, end int
	kind       byte // o, a, s, n, t (true/false), z (null)
	keys       []string
	keyStart   []int // where each member's key starts
	children   []*node
}

type scanner struct {
	src []byte
	pos int
}

func (s *scanner) space() {
	for s.pos < len(s.src) && (s.src[s.pos] == ' ' || s.src[s.pos] == '\t' || s.src[s.pos] == '\n' || s.src[s.pos] == '\r') {
		s.pos++
	}
}

func (s *scanner) fail(what string) error {
	return fmt.Errorf("Invalid JSON at byte %d: %s", s.pos, what)
}

func (s *scanner) value(depth int) (*node, error) {
	if depth > 200 {
		return nil, s.fail("nested too deeply")
	}
	s.space()
	if s.pos >= len(s.src) {
		return nil, s.fail("unexpected end")
	}
	n := &node{start: s.pos}
	switch c := s.src[s.pos]; {
	case c == '{':
		n.kind = 'o'
		s.pos++
		s.space()
		if s.pos < len(s.src) && s.src[s.pos] == '}' {
			s.pos++
			break
		}
		for {
			s.space()
			ks := s.pos
			key, err := s.str()
			if err != nil {
				return nil, err
			}
			s.space()
			if s.pos >= len(s.src) || s.src[s.pos] != ':' {
				return nil, s.fail("expected :")
			}
			s.pos++
			child, err := s.value(depth + 1)
			if err != nil {
				return nil, err
			}
			n.keys, n.keyStart, n.children = append(n.keys, key), append(n.keyStart, ks), append(n.children, child)
			s.space()
			if s.pos < len(s.src) && s.src[s.pos] == ',' {
				s.pos++
				continue
			}
			if s.pos < len(s.src) && s.src[s.pos] == '}' {
				s.pos++
				break
			}
			return nil, s.fail("expected , or }")
		}
	case c == '[':
		n.kind = 'a'
		s.pos++
		s.space()
		if s.pos < len(s.src) && s.src[s.pos] == ']' {
			s.pos++
			break
		}
		for {
			child, err := s.value(depth + 1)
			if err != nil {
				return nil, err
			}
			n.children = append(n.children, child)
			s.space()
			if s.pos < len(s.src) && s.src[s.pos] == ',' {
				s.pos++
				continue
			}
			if s.pos < len(s.src) && s.src[s.pos] == ']' {
				s.pos++
				break
			}
			return nil, s.fail("expected , or ]")
		}
	case c == '"':
		n.kind = 's'
		if _, err := s.str(); err != nil {
			return nil, err
		}
	default:
		for s.pos < len(s.src) && strings.IndexByte("{}[],: \t\r\n", s.src[s.pos]) < 0 {
			s.pos++
		}
		lit := string(s.src[n.start:s.pos])
		switch lit {
		case "true", "false":
			n.kind = 't'
		case "null":
			n.kind = 'z'
		default:
			if _, err := strconv.ParseFloat(lit, 64); err != nil || lit == "" {
				return nil, s.fail("unexpected " + strconv.Quote(lit))
			}
			n.kind = 'n'
		}
	}
	n.end = s.pos
	return n, nil
}

func (s *scanner) str() (string, error) {
	if s.pos >= len(s.src) || s.src[s.pos] != '"' {
		return "", s.fail("expected a string")
	}
	start := s.pos
	s.pos++
	for s.pos < len(s.src) {
		switch s.src[s.pos] {
		case '\\':
			s.pos += 2
			continue
		case '"':
			s.pos++
			var v string
			if err := json.Unmarshal(s.src[start:s.pos], &v); err != nil {
				return "", s.fail("invalid string")
			}
			return v, nil
		}
		s.pos++
	}
	return "", s.fail("unterminated string")
}

func parse(src []byte) (*node, error) {
	s := &scanner{src: src}
	n, err := s.value(0)
	if err != nil {
		return nil, err
	}
	s.space()
	if s.pos != len(src) {
		return nil, s.fail("trailing data")
	}
	return n, nil
}

// splitPointer decodes an RFC 6901 pointer.
func splitPointer(p string) ([]string, error) {
	if p == "" {
		return nil, nil
	}
	if !strings.HasPrefix(p, "/") {
		return nil, errors.New("A pointer starts with /")
	}
	parts := strings.Split(p[1:], "/")
	for i, part := range parts {
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
	}
	return parts, nil
}

func index(part string, n int, allowEnd bool) (int, error) {
	if allowEnd && part == "-" {
		return n, nil
	}
	i, err := strconv.Atoi(part)
	if err != nil || i < 0 || (i > n || (!allowEnd && i == n)) || (len(part) > 1 && part[0] == '0') {
		return 0, fmt.Errorf("No item %s", part)
	}
	return i, nil
}

func (n *node) member(key string) int {
	for i, k := range n.keys {
		if k == key {
			return i
		}
	}
	return -1
}

// lookup walks to the parent of the pointer's last token.
func lookup(root *node, parts []string) (*node, error) {
	cur := root
	for _, part := range parts {
		switch cur.kind {
		case 'o':
			i := cur.member(part)
			if i < 0 {
				return nil, fmt.Errorf("No field %q", part)
			}
			cur = cur.children[i]
		case 'a':
			i, err := index(part, len(cur.children), false)
			if err != nil {
				return nil, err
			}
			cur = cur.children[i]
		default:
			return nil, fmt.Errorf("%q is not inside an object or list", part)
		}
	}
	return cur, nil
}

// indentOf returns the whitespace that starts the line holding pos.
func indentOf(src []byte, pos int) string {
	line := bytes.LastIndexByte(src[:pos], '\n') + 1
	end := line
	for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
		end++
	}
	return string(src[line:end])
}

// unit is one level of indentation used by the file, guessed from its
// first indented line (two spaces when the file is on one line).
func unit(src []byte) string {
	for _, line := range bytes.Split(src, []byte("\n")) {
		trimmed := bytes.TrimLeft(line, " \t")
		if len(trimmed) < len(line) && len(trimmed) > 0 {
			return string(line[:len(line)-len(trimmed)])
		}
	}
	return "  "
}

// encode writes v compactly when the file is compact, or indented to sit at
// the given indentation.
func encode(v json.RawMessage, multiline bool, indent, step string) ([]byte, error) {
	var parsed any
	if err := json.Unmarshal(v, &parsed); err != nil {
		return nil, errors.New("The new value is not valid JSON")
	}
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	if multiline {
		e.SetIndent(indent, step)
	}
	if err := e.Encode(parsed); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func sameJSON(a []byte, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

func splice(src []byte, start, end int, with []byte) []byte {
	out := make([]byte, 0, len(src)-(end-start)+len(with))
	out = append(out, src[:start]...)
	out = append(out, with...)
	return append(out, src[end:]...)
}

// Apply changes a JSON document in place, rewriting only the bytes of the
// changed values: indentation, key order, number formatting and every
// untouched value keep their exact original text.
func Apply(src []byte, op Operation) ([]byte, error) {
	root, err := parse(src)
	if err != nil {
		return nil, err
	}
	parts, err := splitPointer(op.Pointer)
	if err != nil {
		return nil, err
	}
	multiline := bytes.IndexByte(bytes.TrimSpace(src), '\n') >= 0
	step := unit(src)
	if len(parts) == 0 {
		if op.Op != "set" {
			return nil, errors.New("Only set can replace a whole file")
		}
		if op.Base != nil && !sameJSON(src[root.start:root.end], op.Base) {
			return nil, ErrConflict
		}
		v, err := encode(op.Value, multiline, "", step)
		if err != nil {
			return nil, err
		}
		return splice(src, root.start, root.end, v), nil
	}
	parent, err := lookup(root, parts[:len(parts)-1])
	if err != nil {
		return nil, err
	}
	last := parts[len(parts)-1]
	// The indentation of the parent's members.
	inner := func() string {
		if len(parent.children) > 0 {
			at := parent.children[0].start
			if parent.kind == 'o' {
				at = parent.keyStart[0]
			}
			if bytes.IndexByte(src[parent.start:at], '\n') >= 0 {
				return indentOf(src, at)
			}
		}
		return indentOf(src, parent.start) + step
	}
	switch op.Op {
	case "set":
		if parent.kind == 'o' {
			if i := parent.member(last); i >= 0 {
				child := parent.children[i]
				if op.Base != nil && !sameJSON(src[child.start:child.end], op.Base) {
					return nil, ErrConflict
				}
				v, err := encode(op.Value, multiline, indentOf(src, child.start), step)
				if err != nil {
					return nil, err
				}
				return splice(src, child.start, child.end, v), nil
			}
			if op.Base != nil && string(bytes.TrimSpace(op.Base)) != "null" {
				return nil, ErrConflict
			}
			return addMember(src, parent, last, op.Value, multiline, inner(), step)
		}
		if parent.kind != 'a' {
			return nil, fmt.Errorf("%q is not inside an object or list", last)
		}
		i, err := index(last, len(parent.children), false)
		if err != nil {
			return nil, err
		}
		child := parent.children[i]
		if op.Base != nil && !sameJSON(src[child.start:child.end], op.Base) {
			return nil, ErrConflict
		}
		v, err := encode(op.Value, multiline, indentOf(src, child.start), step)
		if err != nil {
			return nil, err
		}
		return splice(src, child.start, child.end, v), nil
	case "insert":
		if parent.kind != 'a' {
			return nil, errors.New("Records can only be added to a list")
		}
		i, err := index(last, len(parent.children), true)
		if err != nil {
			return nil, err
		}
		ind := inner()
		v, err := encode(op.Value, multiline, ind, step)
		if err != nil {
			return nil, err
		}
		sep := []byte(", ")
		if multiline {
			sep = []byte(",\n" + ind)
		}
		if len(parent.children) == 0 {
			body := v
			if multiline {
				body = []byte("\n" + ind + string(v) + "\n" + indentOf(src, parent.start))
			}
			return splice(src, parent.start+1, parent.end-1, body), nil
		}
		if i == len(parent.children) {
			end := parent.children[i-1].end
			return splice(src, end, end, append(sep, v...)), nil
		}
		at := parent.children[i].start
		return splice(src, at, at, append(v, sep...)), nil
	case "remove":
		var idx int
		if parent.kind == 'o' {
			if idx = parent.member(last); idx < 0 {
				return nil, fmt.Errorf("No field %q", last)
			}
		} else if parent.kind == 'a' {
			if idx, err = index(last, len(parent.children), false); err != nil {
				return nil, err
			}
		} else {
			return nil, fmt.Errorf("%q is not inside an object or list", last)
		}
		child := parent.children[idx]
		if op.Base != nil && !sameJSON(src[child.start:child.end], op.Base) {
			return nil, ErrConflict
		}
		start := child.start
		if parent.kind == 'o' {
			start = parent.keyStart[idx]
		}
		switch {
		case len(parent.children) == 1:
			// The container becomes empty: keep its brackets only.
			return splice(src, parent.start+1, parent.end-1, nil), nil
		case idx == len(parent.children)-1:
			// Drop the separator before the last member.
			prev := parent.children[idx-1].end
			return splice(src, prev, child.end, nil), nil
		default:
			next := parent.children[idx+1].start
			if parent.kind == 'o' {
				next = parent.keyStart[idx+1]
			}
			return splice(src, start, next, nil), nil
		}
	}
	return nil, fmt.Errorf("Unknown operation %q", op.Op)
}

func addMember(src []byte, parent *node, key string, value json.RawMessage, multiline bool, ind, step string) ([]byte, error) {
	v, err := encode(value, multiline, ind, step)
	if err != nil {
		return nil, err
	}
	k, _ := json.Marshal(key)
	member := append(append(k, ':', ' '), v...)
	if len(parent.children) == 0 {
		body := member
		if multiline {
			body = []byte("\n" + ind + string(member) + "\n" + indentOf(src, parent.start))
		}
		return splice(src, parent.start+1, parent.end-1, body), nil
	}
	end := parent.children[len(parent.children)-1].end
	sep := ", "
	if multiline {
		sep = ",\n" + ind
	}
	return splice(src, end, end, append([]byte(sep), member...)), nil
}
