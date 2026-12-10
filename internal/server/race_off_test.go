//go:build !race

package server

// raceEnabled loosens wall-clock budgets: the race detector slows Core
// several times over.
const raceEnabled = false
