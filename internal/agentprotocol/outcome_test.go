package agentprotocol

import (
	"errors"
	"fmt"
	"testing"
)

func TestOutcomeUnknown(t *testing.T) {
	err := OutcomeUnknown("The server went offline during the operation")
	if err.Error() != "The server went offline during the operation" || !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("%v", err)
	}
	if wrapped := fmt.Errorf("waited: %w", err); !errors.Is(wrapped, ErrOutcomeUnknown) {
		t.Fatal("wrapped")
	}
	if errors.Is(errors.New("Its outcome is unknown"), ErrOutcomeUnknown) {
		t.Fatal("text alone")
	}
}
