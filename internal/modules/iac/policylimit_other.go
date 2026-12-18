//go:build !linux && !windows

package iac

import "errors"

// Elsewhere Core cannot limit an evaluation process, so policies are never
// evaluated: they fail closed.

func limitsAvailable() bool { return false }

func limitProcess(int64) error { return errors.New("no process limits") }

func closeProcess() error { return errors.New("no process limits") }
