package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
)

// dockerContainer is a running container and what it mounts.
type dockerContainer struct {
	Names  []string
	Mounts []struct {
		Type, Name, Source, Destination string
	}
}

// inUse lists the running containers that mount the host path p, or a
// directory above or below it, as a volume or a bind mount: writing there
// while they run could corrupt their data. Without Docker on the server
// nothing uses it.
func (c *Client) inUse(ctx context.Context, p string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://docker/containers/json", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.docker.Do(req)
	var dial *net.OpError
	if errors.As(err, &dial) && dial.Op == "dial" {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Could not ask Docker which containers use %s: %v", p, err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("Could not ask Docker which containers use %s (HTTP %d)", p, res.StatusCode)
	}
	var containers []dockerContainer
	if err := json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&containers); err != nil {
		return nil, errors.New("Invalid container list from Docker")
	}
	// Paths are compared as host paths, and where backup mounts reach them,
	// as the agent sees them, so C:\x and /C/x through the same mount meet.
	overlap := func(a, b string) bool {
		_, below := under(hostKey(a), hostKey(b))
		_, above := under(hostKey(b), hostKey(a))
		return below || above
	}
	seen, _, seenErr := c.translate(p)
	names := []string{}
	for _, ct := range containers {
		for _, m := range ct.Mounts {
			if m.Source == "" {
				continue
			}
			mounted, _, err := c.translate(m.Source)
			if overlap(p, m.Source) || (len(c.config.BackupMounts) > 0 && seenErr == nil && err == nil && overlap(filepath.ToSlash(seen), filepath.ToSlash(mounted))) {
				name := strings.TrimPrefix(strings.Join(ct.Names, ","), "/")
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
				break
			}
		}
	}
	slices.Sort(names)
	return names, nil
}
