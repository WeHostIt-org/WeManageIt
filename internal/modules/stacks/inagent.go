//go:build !probe_lean

package stacks

// inAgent is set in builds for agents (AGENT_TAGS, scripts/package-agents.sh).
// They have no database and fetch no commits, so what needs either is left
// out of them, and with it the whole PostgreSQL driver.
const inAgent = false
