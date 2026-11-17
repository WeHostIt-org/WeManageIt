//go:build unix

package filechannel

import "syscall"

// noFollow refuses to open a link as a part file.
const noFollow = syscall.O_NOFOLLOW
