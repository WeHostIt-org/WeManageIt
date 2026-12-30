package agent

import (
	"context"
	"syscall"
	"time"
)

const (
	netlinkNetfilter = 12
	// nftablesGroup is NFNLGRP_NFTABLES: what changes in the ruleset.
	nftablesGroup = 7
)

// watchRuleset tells changed when the kernel says that the nftables ruleset
// changed. It only listens. The channel is closed when it cannot.
func watchRuleset(ctx context.Context, changed chan<- struct{}) {
	defer close(changed)
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, netlinkNetfilter)
	if err != nil {
		return
	}
	defer syscall.Close(fd)
	if syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: 1 << (nftablesGroup - 1)}) != nil {
		return
	}
	// So that it looks at ctx once a second.
	if syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 1}) != nil {
		return
	}
	buf := make([]byte, 64<<10)
	for ctx.Err() == nil {
		n, _, err := syscall.Recvfrom(fd, buf, 0)
		switch err {
		case nil, syscall.ENOBUFS: // more changed than fits: that is a change too
			if n == 0 && err == nil {
				continue
			}
			select {
			case changed <- struct{}{}:
			default:
			}
		case syscall.EAGAIN, syscall.EINTR:
		default:
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			return
		}
	}
}
