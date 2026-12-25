//go:build linux && race

package iac

// dataFactor: the race detector maps writable shadow memory of two and a
// half times each heap arena, all of which counts as data. Without room for
// it, a second 64 MB arena alone passes the limit, and whether the heap
// needs one depends on how far the collector lags on a busy machine.
const dataFactor = 4
