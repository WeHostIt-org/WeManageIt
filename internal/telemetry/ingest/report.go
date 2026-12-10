package ingest

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// eachLine calls fn with each line of body (without its "\n") and its
// number from 1, until fn returns false. Unlike splitting the body, it
// keeps no list of lines, so a body of empty lines costs nothing.
func eachLine(body []byte, fn func(n int, line []byte) bool) {
	for n := 1; len(body) > 0; n++ {
		line := body
		if i := bytes.IndexByte(body, '\n'); i >= 0 {
			line, body = body[:i], body[i+1:]
		} else {
			body = nil
		}
		if !fn(n, line) {
			return
		}
	}
}

// PushReport says what a push protocol accepted and rejected, in one shape for
// every protocol: the Ingestion page, the "Send Test Data" button, the
// preview and the generic HTTP endpoint all return it.
type PushReport struct {
	// Accepted counts the samples or log lines that will be stored.
	Accepted int `json:"accepted"`
	// Rejected counts the lines, records or entries refused, with the
	// first few in Rejections.
	Rejected   int         `json:"rejected"`
	Rejections []Rejection `json:"rejections"`
	// Dropped counts values left out on purpose, by reason (such as
	// "string field"), which are not errors.
	Dropped map[string]int `json:"dropped,omitempty"`
}

// Rejection is one refused line or record. Line counts from 1; 0 means the
// request as a whole.
type Rejection struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
	Text   string `json:"text,omitempty"`
}

// maxRejections is how many rejections a report keeps; the count goes on.
const maxRejections = 50

// maxRejectText is how much of a refused line a report repeats.
const maxRejectText = 200

// Reject records a refused line.
func (r *PushReport) Reject(line int, reason, text string) {
	r.Rejected++
	if r.Rejections == nil {
		r.Rejections = []Rejection{}
	}
	if len(r.Rejections) < maxRejections {
		r.Rejections = append(r.Rejections, Rejection{Line: line, Reason: reason, Text: clip(text)})
	}
}

// Drop counts a value left out on purpose.
func (r *PushReport) Drop(reason string, n int) {
	if n <= 0 {
		return
	}
	if r.Dropped == nil {
		r.Dropped = map[string]int{}
	}
	r.Dropped[reason] += n
}

// Merge adds another report's counts.
func (r *PushReport) Merge(o PushReport) {
	r.Accepted += o.Accepted
	for _, x := range o.Rejections {
		r.Reject(x.Line, x.Reason, x.Text)
	}
	r.Rejected += o.Rejected - len(o.Rejections)
	for k, v := range o.Dropped {
		r.Drop(k, v)
	}
}

// Summary is the first rejection's reason with the count, for protocols
// whose clients expect one message.
func (r PushReport) Summary() string {
	if r.Rejected == 0 || len(r.Rejections) == 0 {
		return ""
	}
	first := r.Rejections[0]
	var b strings.Builder
	b.WriteString(first.Reason)
	if first.Line > 0 {
		b.WriteString(" (line ")
		b.WriteString(itoa(first.Line))
		b.WriteString(")")
	}
	if r.Rejected > 1 {
		b.WriteString("; ")
		b.WriteString(itoa(r.Rejected - 1))
		b.WriteString(" more rejected")
	}
	return b.String()
}

func clip(s string) string {
	if len(s) <= maxRejectText {
		return s
	}
	s = s[:maxRejectText]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// Accept counts what a batch will store: samples and log lines.
func (r *PushReport) Accept(b Batch) {
	r.Accepted += b.samples() + len(b.Logs)
}
