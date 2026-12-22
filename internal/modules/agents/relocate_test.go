package agents

import (
	"errors"
	"strings"
	"testing"
)

func TestRelocateOlderAgent(t *testing.T) {
	if err := relocateError(errors.New("Unknown agent operation")); !strings.Contains(err.Error(), "predates Relocate Stack") || !strings.Contains(err.Error(), "Upgrade the agent") {
		t.Fatal(err)
	}
	other := errors.New("Not enough space")
	if relocateError(other) != other {
		t.Fatal("another error was replaced")
	}
}
