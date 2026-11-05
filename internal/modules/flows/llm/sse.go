package llm

import (
	"bufio"
	"io"
	"strings"
)

// readSSE calls fn with each server-sent event's data until the stream
// ends, [DONE] arrives or fn returns false.
func readSSE(r io.Reader, fn func(data string) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	var data strings.Builder
	flush := func() bool {
		if data.Len() == 0 {
			return true
		}
		d := data.String()
		data.Reset()
		if d == "[DONE]" {
			return false
		}
		return fn(d)
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if !flush() {
				return nil
			}
			continue
		}
		if v, ok := strings.CutPrefix(line, "data:"); ok {
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(v, " "))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	flush()
	return nil
}

// ReadEvents reads server-sent events as readSSE does, for other clients
// of event streams (MCP).
func ReadEvents(r io.Reader, fn func(data string) bool) error { return readSSE(r, fn) }
