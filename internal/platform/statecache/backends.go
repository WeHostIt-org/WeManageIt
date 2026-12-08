package statecache

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"
)

// Doer runs one Valkey command (valkey.Client or valkey.Pool).
type Doer interface {
	Do(ctx context.Context, args ...string) (any, error)
}

// Valkey is a Backend on a Valkey server.
type Valkey struct{ Client Doer }

func (v Valkey) Get(ctx context.Context, key string) (string, bool, error) {
	r, err := v.Client.Do(ctx, "GET", key)
	if err != nil {
		return "", false, err
	}
	if r == nil {
		return "", false, nil
	}
	s, ok := r.(string)
	if !ok {
		return "", false, errors.New("valkey: unexpected GET reply")
	}
	return s, true, nil
}

func (v Valkey) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	_, err := v.Client.Do(ctx, "SET", key, value, "PX", strconv.FormatInt(max(ttl.Milliseconds(), 1), 10))
	return err
}

func (v Valkey) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	r, err := v.Client.Do(ctx, "SET", key, value, "NX", "PX", strconv.FormatInt(max(ttl.Milliseconds(), 1), 10))
	return err == nil && r != nil, err
}

func (v Valkey) Del(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := v.Client.Do(ctx, append([]string{"DEL"}, keys...)...)
	return err
}

// Memory is a Backend in this process, for tests and for a Core started
// without Valkey (server.New without Options.Valkey, as tests do).
type Memory struct {
	mu   sync.Mutex
	data map[string]memoryEntry
	// Fail, when set, makes every call fail with it, as if Valkey went away.
	Fail error
	// Full, when set, refuses writes (SET) as Valkey does at its memory
	// limit with noeviction; reads and deletes still work.
	Full bool
}

type memoryEntry struct {
	value   string
	expires time.Time
}

func (m *Memory) get(key string) (memoryEntry, bool) {
	e, ok := m.data[key]
	if ok && time.Now().After(e.expires) {
		delete(m.data, key)
		return e, false
	}
	return e, ok
}

func (m *Memory) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return "", false, m.Fail
	}
	e, ok := m.get(key)
	return e.value, ok, nil
}

func (m *Memory) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return m.Fail
	}
	if m.Full {
		return errFullMemory
	}
	if m.data == nil {
		m.data = map[string]memoryEntry{}
	}
	m.data[key] = memoryEntry{value, time.Now().Add(ttl)}
	return nil
}

func (m *Memory) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	if m.Fail != nil {
		m.mu.Unlock()
		return false, m.Fail
	}
	_, exists := m.get(key)
	m.mu.Unlock()
	if exists {
		return false, nil
	}
	return true, m.Set(ctx, key, value, ttl)
}

func (m *Memory) Del(_ context.Context, keys ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return m.Fail
	}
	for _, k := range keys {
		delete(m.data, k)
	}
	return nil
}

// SetFull makes writes be refused as when Valkey is full, or work again.
func (m *Memory) SetFull(full bool) {
	m.mu.Lock()
	m.Full = full
	m.mu.Unlock()
}

// errFullMemory is what Valkey answers a write at its memory limit.
var errFullMemory = errors.New("OOM command not allowed when used memory > 'maxmemory'.")

// SetFail makes calls fail (err) or work again (nil).
func (m *Memory) SetFail(err error) {
	m.mu.Lock()
	m.Fail = err
	m.mu.Unlock()
}
