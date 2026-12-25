package errortracking

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/klauspost/compress/gzip"

	"wemanageit/internal/platform/intake"
	"wemanageit/internal/platform/tenant"
)

// load is how much a project sent, read from the database twice a minute
// and counted on in between, on each Core.
type load struct {
	mu    sync.Mutex
	read  time.Time
	start time.Time // of the hour
	hour  int64
	usual int64 // events an hour over the last seven days
	month int64 // of the whole tenant
	most  *int64
	told  *atomic.Bool
}

// spike is the number of events in an hour that is one.
func (l *load) spike() int64 { return max(spikeFrom, spikeTimes*l.usual) }

// counted is what a caller reads of a load, and how it adds an event.
type counted struct {
	load
	add func()
}

func (m *Module) load(ctx context.Context, p *known, now time.Time) (*counted, error) {
	v, _ := m.busy.LoadOrStore(p.ID, &load{told: &atomic.Bool{}})
	l := v.(*load)
	l.mu.Lock()
	defer l.mu.Unlock()
	start := now.Truncate(time.Hour)
	if !l.start.Equal(start) {
		l.told.Store(false)
	}
	if now.Sub(l.read) >= 30*time.Second || !l.start.Equal(start) {
		if err := m.DB.QueryRow(ctx, `SELECT COALESCE(sum(events) FILTER (WHERE hour=$2),0)::bigint,(COALESCE(sum(events) FILTER (WHERE hour<$2),0)/168)::bigint FROM error_hours WHERE project_id=$1 AND hour>=$3`,
			p.ID, start, start.AddDate(0, 0, -7)).Scan(&l.hour, &l.usual); err != nil {
			return nil, err
		}
		l.month, l.most = 0, nil
		if p.tenant != tenant.Platform && m.Limit != nil {
			if l.most = m.Limit(ctx, p.tenant); l.most != nil {
				if err := m.DB.QueryRow(ctx, `SELECT COALESCE(sum(events),0)::bigint FROM error_usage WHERE tenant_id=$1 AND month=$2::date`, int64(p.tenant), now.Format("2006-01")+"-01").Scan(&l.month); err != nil {
					return nil, err
				}
			}
		}
		l.read, l.start = now, start
	}
	return &counted{load: load{hour: l.hour, usual: l.usual, month: l.month, most: l.most, told: l.told}, add: func() {
		l.mu.Lock()
		l.hour++
		l.month++
		l.mu.Unlock()
	}}, nil
}

// maxOpenMaps and maxOpenSize are how many source maps, and bytes of them,
// stay read; each can take many times its size in memory. One tenant's are
// at most half of the maps, so it cannot push out everyone else's. mapsAMinute
// is how many a project may have read in a minute, and filesAnEvent how many
// built files of one event are looked up: whoever has a project's key chooses
// the files an event names. parsers is how many maps are read at once, one of
// each project and two of each tenant, and mapWait how long an event or a
// person waits for that; places in the event then stay as they were built.
const (
	maxOpenMaps  = 4
	maxOpenSize  = 32 << 20
	parsers      = 4
	mapWait      = 4 * time.Second
	mapsAMinute  = 60
	filesAnEvent = 8
)

// resolve replaces places in built files by where they were written, with
// the project's source maps.
func (m *Module) resolve(ctx context.Context, owner tenant.ID, project string, e *Event) {
	tried := map[string]*parsedMap{}
	for i := range e.Exceptions {
		for j := range e.Exceptions[i].Frames {
			f := &e.Exceptions[i].Frames[j]
			if f.Mapped || f.Line < 1 || f.Column < 1 {
				continue
			}
			file := fileName(f.address)
			c, ok := tried[file]
			if !ok {
				if len(tried) == filesAnEvent {
					continue
				}
				var err error
				if c, err = m.sourceMap(ctx, owner, project, e.Release, file, e.debugIDs[f.address]); err != nil {
					slog.WarnContext(ctx, "Errors: a source map could not be read", "project", project, "error", err)
				}
				tried[file] = c
			}
			if c != nil {
				lookup(c.content, f)
			}
		}
	}
}

// sourceMap finds the map of a built file: by the build's own ID, or by the
// release and the file's name.
func (m *Module) sourceMap(ctx context.Context, owner tenant.ID, project, release, file, debugID string) (*parsedMap, error) {
	var id string
	err := m.DB.QueryRow(ctx, `SELECT id::text FROM error_sourcemaps WHERE project_id=$1 AND ((debug_id<>'' AND debug_id=$2) OR (release<>'' AND release=$3 AND file=$4)) ORDER BY debug_id=$2 DESC LIMIT 1`, project, debugID, release, file).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if x := m.openMap(id); x != nil {
		return x, nil
	}
	// Reading a map takes much time and memory. Only the project's own
	// events wait for its map, and only while whoever sent them does.
	leave, err := m.parsing.Wait(ctx, parsingSeats(owner, project)...)
	if err != nil {
		return nil, err
	}
	defer leave()
	if x := m.openMap(id); x != nil { // read while this one waited
		return x, nil
	}
	if !m.rate.Key("m:"+project, mapsAMinute, m.now()) {
		return nil, nil
	}
	var packed []byte
	if err = m.DB.QueryRow(ctx, `SELECT body FROM error_sourcemaps WHERE id=$1`, id).Scan(&packed); err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(z, maxMap+1))
	if err != nil {
		return nil, err
	}
	c, err := parseMap(b)
	if err != nil {
		return nil, err
	}
	x := parsedMap{id, owner, c, len(b)}
	m.mapsMu.Lock()
	defer m.mapsMu.Unlock()
	kept, size, own := []parsedMap{x}, len(b), 1
	for _, old := range m.maps {
		if old.tenant == owner {
			own++
		}
		if len(kept) == maxOpenMaps || size+old.size > maxOpenSize || (old.tenant == owner && own > maxOpenMaps/2) {
			continue
		}
		kept, size = append(kept, old), size+old.size
	}
	m.maps = kept
	return &x, nil
}

func parsingSeats(owner tenant.ID, project string) []intake.Seat {
	return []intake.Seat{{Key: "", Most: parsers}, {Key: "t:" + strconv.FormatInt(int64(owner), 10), Most: parsers / 2}, {Key: "p:" + project, Most: 1}}
}

// openMap is a map that is still read, which makes it the latest used.
func (m *Module) openMap(id string) *parsedMap {
	m.mapsMu.Lock()
	defer m.mapsMu.Unlock()
	for i, x := range m.maps {
		if x.id == id {
			copy(m.maps[1:i+1], m.maps[:i])
			m.maps[0] = x
			return &x
		}
	}
	return nil
}
