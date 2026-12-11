//go:build race

package patterns

// raceEnabled is set when tests run with -race, which slows code several
// times over: wall-clock budgets are then logged, not enforced.
const raceEnabled = true
