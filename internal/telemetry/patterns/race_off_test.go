//go:build !race

package patterns

// raceEnabled is set when tests run with -race; see race_on_test.go.
const raceEnabled = false
