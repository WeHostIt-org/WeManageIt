package winps

import (
	"errors"
	"flag"
	"runtime"
)

// ErrTest is what a test gets instead of a change to the computer it runs on.
var ErrTest = errors.New("a test does not run this on a real computer: give it a stand-in")

// UnderTest reports whether this program is a test binary. Only those have
// the flag test.v; package testing stays out of the agent this way.
func UnderTest() bool { return flag.Lookup("test.v") != nil }

// refused reports whether the scripts stay unrun: in a test on Windows they
// would restart, patch and reconfigure the developer's own computer, also
// with stand-ins, which do not cover every command.
func refused(goos string, test bool) bool { return goos == "windows" && test }

func refusedHere() bool { return refused(runtime.GOOS, UnderTest()) }
