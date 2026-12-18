package valkey

import (
	"context"
	"errors"
	"strconv"
	"time"

	"wemanageit/internal/platform"
)

// LimitScript counts a hit in a sliding window kept as a sorted set of hit
// times, on the server's clock so every Core agrees. It returns 1, without
// recording the hit, when the key already has max hits in the window.
const LimitScript = `local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local window = tonumber(ARGV[1])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - window)
if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[2]) then return 1 end
redis.call('ZADD', KEYS[1], now, ARGV[3])
redis.call('PEXPIRE', KEYS[1], window)
return 0`

// CountScript adds ARGV[1] to the counter KEYS[1] and sets its expiry to
// ARGV[2] seconds in one step, so a counter never outlives its window
// (INCRBY and EXPIRE sent apart could leave one without an expiry).
const CountScript = `local n = redis.call('INCRBY', KEYS[1], ARGV[1])
redis.call('EXPIRE', KEYS[1], ARGV[2])
return n`

// MarkScript writes ARGV[1] .. '.' .. ARGV[2] to KEYS[1] for ARGV[3]
// milliseconds only when the sequence ARGV[1] is above the one the key
// holds, so an older delivery committed late never replaces a newer one.
// It returns 1 when it wrote.
const MarkScript = `local cur = redis.call('GET', KEYS[1])
if cur then
  local seq = tonumber(string.match(cur, '^(%d+)%.'))
  if seq and seq >= tonumber(ARGV[1]) then return 0 end
end
redis.call('SET', KEYS[1], ARGV[1] .. '.' .. ARGV[2], 'PX', ARGV[3])
return 1`

// Store is a shared.Store on a Valkey server. Prefix starts every key and
// channel, so several WeManageIt instances can share one server.
type Store struct {
	Client *Client
	Prefix string
	// Failed, when set, is called when a command fails.
	Failed func(error)
}

func (s *Store) failed(err error) error {
	var refused Error
	if err != nil && s.Failed != nil && !errors.As(err, &refused) {
		s.Failed(err)
	}
	return err
}

func (s *Store) Limit(ctx context.Context, key string, max int, window time.Duration) (bool, error) {
	v, err := s.Client.Do(ctx, "EVAL", LimitScript, "1", s.Prefix+"limit:"+key,
		strconv.FormatInt(window.Milliseconds(), 10), strconv.Itoa(max), platform.ID())
	if err != nil {
		return false, s.failed(err)
	}
	n, ok := v.(int64)
	if !ok {
		return false, errors.New("valkey: unexpected rate limit reply")
	}
	return n == 1, nil
}

func (s *Store) Publish(ctx context.Context, topic, message string) error {
	_, err := s.Client.Do(ctx, "PUBLISH", s.Prefix+topic, message)
	return s.failed(err)
}
