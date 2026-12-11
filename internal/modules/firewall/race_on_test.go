//go:build race

package firewall

// raceEnabled: timings under the race detector are not budgets.
const raceEnabled = true
