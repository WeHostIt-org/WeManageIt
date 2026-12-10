package valkey

import (
	"context"
	"fmt"
	"strings"
)

// MonitorCommands are the only commands Monitor sends: read-only
// commands for watching a server (docs/DATABASES.md). Each entry is the
// command, or "command subcommand", in upper case. MONITOR, KEYS, SCAN,
// DEBUG and CONFIG are never among them: CONFIG GET can read the server's
// password.
var MonitorCommands = []string{
	"PING", "INFO", "DBSIZE",
	"CLIENT LIST", "SLOWLOG GET", "SLOWLOG LEN",
	"LATENCY LATEST", "LATENCY HISTORY",
	"PUBSUB CHANNELS", "PUBSUB NUMSUB", "PUBSUB NUMPAT",
	"MEMORY STATS",
}

// MonitorACL is the ACL rule set a monitoring user needs (Valkey 7 and
// later, and Redis 7): the read commands in MonitorCommands, plus CLIENT
// SETNAME so the connection carries its name, and no keys or channels.
const MonitorACL = "resetkeys resetchannels -@all +ping +info +dbsize +client|list +client|setname +slowlog|get +slowlog|len +latency|latest +latency|history +pubsub|channels +pubsub|numsub +pubsub|numpat +memory|stats"

// monitorLimits caps the replies that can grow with the server's load.
var monitorLimits = map[string]int{"SLOWLOG GET": 128}

// allowed reports whether args is one of MonitorCommands, and refuses
// list sizes over the caps.
func allowed(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("valkey: no command")
	}
	name := strings.ToUpper(args[0])
	if len(args) > 1 {
		if sub := name + " " + strings.ToUpper(args[1]); contains(MonitorCommands, sub) {
			if max, ok := monitorLimits[sub]; ok {
				if len(args) != 3 || !smallCount(args[2], max) {
					return fmt.Errorf("valkey: %s needs a count from 1 to %d", sub, max)
				}
			}
			return nil
		}
	}
	if contains(MonitorCommands, name) {
		return nil
	}
	return fmt.Errorf("valkey: %s is not a monitoring command", name)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func smallCount(s string, max int) bool {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
		n = n*10 + int(r-'0')
		if n > max {
			return false
		}
	}
	return n >= 1
}

// Monitor runs one read-only monitoring command (see MonitorCommands);
// anything else is refused before it reaches the server. RESP2 carries
// every reply these commands give.
func (c *Client) Monitor(ctx context.Context, args ...string) (any, error) {
	if err := allowed(args); err != nil {
		return nil, err
	}
	return c.Do(ctx, args...)
}
