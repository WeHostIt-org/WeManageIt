package valkey

import "testing"

func TestMonitorAllowsOnlyReadCommands(t *testing.T) {
	for _, args := range [][]string{{"PING"}, {"info"}, {"INFO", "stats"}, {"client", "list"}, {"SLOWLOG", "GET", "128"}, {"MEMORY", "STATS"}, {"pubsub", "numpat"}} {
		if err := allowed(args); err != nil {
			t.Errorf("%v refused: %v", args, err)
		}
	}
	for _, args := range [][]string{{}, {"MONITOR"}, {"KEYS", "*"}, {"SCAN", "0"}, {"DEBUG", "SLEEP", "1"}, {"CONFIG", "GET", "requirepass"},
		{"FLUSHALL"}, {"CLIENT", "KILL", "x"}, {"SLOWLOG", "RESET"}, {"SLOWLOG", "GET"}, {"SLOWLOG", "GET", "100000"}, {"SLOWLOG", "GET", "-1"}, {"LATENCY", "RESET"}, {"SET", "a", "b"}} {
		if err := allowed(args); err == nil {
			t.Errorf("%v allowed", args)
		}
	}
}
