//go:build !race

package secanalytics

// raceEnabled says the race detector is on: wall-clock budgets only log.
const raceEnabled = false
