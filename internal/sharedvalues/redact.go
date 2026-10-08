package sharedvalues

import (
	"io"
	"sort"
	"strings"
	"sync"
)

// Redactor handles matches split across writes and concurrent stdout/stderr.
type Redactor struct {
	mu      sync.Mutex
	out     io.Writer
	values  []string
	pending string
}

func NewRedactor(out io.Writer, values []string) *Redactor {
	unique := map[string]bool{}
	clean := []string{}
	for _, v := range values {
		if v != "" && !unique[v] {
			unique[v] = true
			clean = append(clean, v)
		}
	}
	sort.Slice(clean, func(i, j int) bool { return len(clean[i]) > len(clean[j]) })
	return &Redactor{out: out, values: clean}
}
func (r *Redactor) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending += string(p)
	err := r.drain(false)
	return len(p), err
}
func (r *Redactor) drain(final bool) error {
	var out strings.Builder
	i := 0
	for i < len(r.pending) {
		rest := r.pending[i:]
		matched := false
		wait := false
		for _, value := range r.values {
			if strings.HasPrefix(rest, value) {
				out.WriteString("[REDACTED]")
				i += len(value)
				matched = true
				break
			}
			if strings.HasPrefix(value, rest) {
				if final {
					out.WriteString("[REDACTED]")
					i = len(r.pending)
					matched = true
				} else {
					wait = true
				}
				break
			}
		}
		if wait {
			break
		}
		if !matched {
			out.WriteByte(r.pending[i])
			i++
		}
	}
	r.pending = r.pending[i:]
	if out.Len() > 0 {
		_, err := io.WriteString(r.out, out.String())
		return err
	}
	return nil
}
func (r *Redactor) Finish(result *error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.drain(true); err != nil && *result == nil {
		*result = err
	}
	if *result != nil {
		msg := (*result).Error()
		for _, v := range r.values {
			msg = strings.ReplaceAll(msg, v, "[REDACTED]")
		}
		if msg != (*result).Error() {
			*result = maskedError{cause: *result, message: msg}
		}
	}
}

type maskedError struct {
	cause   error
	message string
}

func (e maskedError) Error() string { return e.message }
func (e maskedError) Unwrap() error { return e.cause }
