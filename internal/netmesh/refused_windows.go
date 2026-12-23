package netmesh

import (
	"errors"
	"syscall"
)

// refusedByHost says a connection was refused (WSAECONNREFUSED).
func refusedByHost(err error) bool { return errors.Is(err, syscall.Errno(10061)) }
