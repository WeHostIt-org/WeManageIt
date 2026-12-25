//go:build linux && !race

package iac

// dataFactor is 1 in the builds people run: the limit is policyMemory.
const dataFactor = 1
