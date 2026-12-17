// Package guac speaks the Guacamole protocol to guacd, the gateway add-on
// that turns RDP and VNC into drawing instructions for the browser. Core
// does the handshake itself, so a desktop's Credential stays between Core
// and guacd, and it reads every instruction from either side within fixed
// limits before passing it on (docs/REMOTE-ACCESS.md, "Graphical
// sessions").
package guac

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits on one instruction. guacd itself keeps instructions far smaller
// (8 KiB); these bound what Core holds in memory for one that is not.
const (
	MaxInstruction = 16 << 10
	MaxElements    = 128
)

// ErrTooLarge is an instruction over the limits.
var ErrTooLarge = errors.New("guac: instruction over the size limits")

// Instruction is one Guacamole instruction: an opcode and its arguments.
type Instruction struct {
	Opcode string
	Args   []string
}

// New builds an instruction.
func New(opcode string, args ...string) Instruction {
	return Instruction{Opcode: opcode, Args: args}
}

// String encodes an instruction: each element as its length in characters,
// a dot and its value, separated by commas and ended by a semicolon.
func (i Instruction) String() string {
	var b strings.Builder
	element := func(s string) {
		b.WriteString(strconv.Itoa(utf8.RuneCountInString(s)))
		b.WriteByte('.')
		b.WriteString(s)
	}
	element(i.Opcode)
	for _, a := range i.Args {
		b.WriteByte(',')
		element(a)
	}
	b.WriteByte(';')
	return b.String()
}

// Bytes is String as bytes.
func (i Instruction) Bytes() []byte { return []byte(i.String()) }

// Reader reads instructions one at a time from a stream it does not trust:
// each is bounded by MaxInstruction bytes and MaxElements elements, and a
// malformed one is an error, never a guess.
type Reader struct {
	r *bufio.Reader
}

// NewReader reads from r.
func NewReader(r io.Reader) *Reader { return &Reader{r: bufio.NewReaderSize(r, 32<<10)} }

// Read returns the next instruction and its encoded form.
func (rd *Reader) Read() (Instruction, []byte, error) {
	var ins Instruction
	raw := make([]byte, 0, 256)
	for n := 0; ; n++ {
		if n >= MaxElements {
			return ins, nil, ErrTooLarge
		}
		// The length, in characters, up to the dot.
		length := 0
		digits := 0
		for {
			c, err := rd.r.ReadByte()
			if err != nil {
				if err == io.EOF && n == 0 && digits == 0 {
					return ins, nil, io.EOF
				}
				return ins, nil, unexpected(err)
			}
			raw = append(raw, c)
			if c == '.' {
				break
			}
			if c < '0' || c > '9' || digits >= 7 {
				return ins, nil, errors.New("guac: malformed element length")
			}
			length = length*10 + int(c-'0')
			digits++
		}
		if digits == 0 {
			return ins, nil, errors.New("guac: malformed element length")
		}
		if length > MaxInstruction || len(raw)+length > MaxInstruction {
			return ins, nil, ErrTooLarge
		}
		// The value: length characters of UTF-8.
		start := len(raw)
		for chars := 0; chars < length; chars++ {
			r, size, err := rd.r.ReadRune()
			if err != nil {
				return ins, nil, unexpected(err)
			}
			if r == utf8.RuneError && size == 1 {
				return ins, nil, errors.New("guac: invalid UTF-8")
			}
			raw = utf8.AppendRune(raw, r)
			if len(raw) > MaxInstruction {
				return ins, nil, ErrTooLarge
			}
		}
		value := string(raw[start:])
		if n == 0 {
			ins.Opcode = value
		} else {
			ins.Args = append(ins.Args, value)
		}
		c, err := rd.r.ReadByte()
		if err != nil {
			return ins, nil, unexpected(err)
		}
		raw = append(raw, c)
		switch c {
		case ',':
			continue
		case ';':
			return ins, raw, nil
		default:
			return ins, nil, fmt.Errorf("guac: unexpected %q after an element", c)
		}
	}
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Split reads every complete instruction in p, for a buffer that holds
// whole instructions. It stops at the first malformed one.
func Split(p []byte) ([]Instruction, [][]byte, error) {
	rd := NewReader(strings.NewReader(string(p)))
	var list []Instruction
	var raws [][]byte
	for {
		ins, raw, err := rd.Read()
		if err == io.EOF {
			return list, raws, nil
		}
		if err != nil {
			return list, raws, err
		}
		list = append(list, ins)
		raws = append(raws, raw)
	}
}
