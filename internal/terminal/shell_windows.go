package terminal

import "errors"

// Shell is unavailable on Windows; agents run on Linux.
func Shell(Spec) (Session, error) {
	return nil, errors.New("Host terminals require a Linux agent")
}
